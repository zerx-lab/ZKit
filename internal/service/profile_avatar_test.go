package service

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"gorm.io/gorm"

	zerxv1 "github.com/zerx-lab/zkit/gen/go/zerx/v1"
	"github.com/zerx-lab/zkit/internal/auth"
	"github.com/zerx-lab/zkit/internal/config"
	"github.com/zerx-lab/zkit/internal/media"
	"github.com/zerx-lab/zkit/internal/model"
	"github.com/zerx-lab/zkit/internal/storage"
)

func profileTestPNG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func profileTestUser(t *testing.T, db *gorm.DB) (model.User, context.Context) {
	t.Helper()
	user := model.User{Email: "avatar@example.com", Name: "Original", Nickname: "Original", Status: true}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	return user, auth.WithClaims(context.Background(), &auth.Claims{UserID: user.ID})
}

func TestUpdateProfileValidatesAvatarBinding(t *testing.T) {
	db := newTestDB(t)
	user, ctx := profileTestUser(t, db)
	cfg := config.StorageConfig{Driver: "local", LocalDir: t.TempDir(), LocalBaseURL: "/uploads", SignedURLTTL: time.Hour}
	store, err := storage.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	svc := AuthService{db: db, media: media.New(store, cfg, []byte("test-sign-key"))}
	pngData := profileTestPNG(t)

	for _, tc := range []struct {
		name, contentType, visibility string
		owner                         uint64
		content                       []byte
		wantError                     bool
	}{
		{"other.png", "image/png", model.VisibilityAuthenticated, user.ID + 1, pngData, true},
		{"private.png", "image/png", model.VisibilityPrivate, user.ID, pngData, true},
		{"document.png", "image/png", model.VisibilityAuthenticated, user.ID, []byte("not an image"), true},
		{"own.png", "image/png", model.VisibilityAuthenticated, user.ID, pngData, false},
		{"public.png", "image/png", model.VisibilityPublic, user.ID, pngData, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			key := "2026/12/" + tc.name
			file := model.File{Key: key, UploadedBy: tc.owner, Visibility: tc.visibility, ContentType: tc.contentType}
			if err := db.Create(&file).Error; err != nil {
				t.Fatal(err)
			}
			if err := store.Save(ctx, key, bytes.NewReader(tc.content), int64(len(tc.content)), tc.contentType); err != nil {
				t.Fatal(err)
			}
			res, err := svc.UpdateProfile(ctx, connect.NewRequest(&zerxv1.UpdateProfileRequest{Nickname: "Updated", Avatar: key}))
			if tc.wantError {
				if connect.CodeOf(err) != connect.CodeInvalidArgument {
					t.Fatalf("invalid avatar accepted: %v", err)
				}
				got, err := gorm.G[model.User](db).Where("id = ?", user.ID).First(ctx)
				if err != nil || got.Avatar != "" || got.Nickname != user.Nickname {
					t.Fatalf("rejected avatar changed profile: %+v, %v", got, err)
				}
				return
			}
			if err != nil || !strings.HasPrefix(res.Msg.GetAvatar(), "/uploads/"+key+"?exp=") {
				t.Fatalf("eligible image was not bound: %v, %v", res, err)
			}
			res, err = svc.UpdateProfile(ctx, connect.NewRequest(&zerxv1.UpdateProfileRequest{Nickname: "Updated again", Avatar: res.Msg.GetAvatar()}))
			if err != nil || !strings.HasPrefix(res.Msg.GetAvatar(), "/uploads/"+key+"?exp=") {
				t.Fatalf("existing local avatar did not round trip: %v, %v", res, err)
			}
		})
	}

	for _, value := range []string{"https://example.com/external.png?variant=small", ""} {
		res, err := svc.UpdateProfile(ctx, connect.NewRequest(&zerxv1.UpdateProfileRequest{Avatar: value}))
		if err != nil || res.Msg.GetAvatar() != value {
			t.Fatalf("avatar %q did not round trip: %v, %v", value, res, err)
		}
	}
}

func TestUpdateProfileRenewsExpiredS3AvatarFromObjectKey(t *testing.T) {
	db := newTestDB(t)
	user, ctx := profileTestUser(t, db)
	const key = "2026/12/portrait.png"
	const objectPath = "/avatars/" + key
	pngData := profileTestPNG(t)
	var objectClock atomic.Int64
	objects := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != objectPath {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") == "" {
			query := r.URL.Query()
			signedAt, timeErr := time.Parse("20060102T150405Z", query.Get("X-Amz-Date"))
			ttl, ttlErr := strconv.ParseInt(query.Get("X-Amz-Expires"), 10, 64)
			if timeErr != nil || ttlErr != nil || query.Get("X-Amz-Signature") == "" || objectClock.Load() >= signedAt.Unix()+ttl {
				http.Error(w, "expired or unsigned", http.StatusForbidden)
				return
			}
		}
		w.Header().Set("Content-Type", "image/png")
		http.ServeContent(w, r, "portrait.png", time.Unix(1, 0), bytes.NewReader(pngData))
	}))
	defer objects.Close()
	cfg := config.StorageConfig{
		Driver: "s3", S3Endpoint: strings.TrimPrefix(objects.URL, "http://"), S3Bucket: "avatars",
		S3AccessKey: "testing", S3SecretKey: "test-secret", S3Region: "us-east-1", SignedURLTTL: time.Second,
	}
	store, err := storage.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	resolver := media.New(store, cfg, nil)
	svc := AuthService{db: db, media: resolver}
	file := model.File{Key: key, UploadedBy: user.ID, Visibility: model.VisibilityAuthenticated, ContentType: "image/png"}
	if err := db.Create(&file).Error; err != nil {
		t.Fatal(err)
	}
	uploadURL := resolver.ResolveFile(key, file.Visibility)
	check := func(rawURL string, wantStatus int) {
		t.Helper()
		r, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := objects.Client().Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		if res.StatusCode != wantStatus {
			t.Fatalf("object response %d, want %d", res.StatusCode, wantStatus)
		}
		if wantStatus == http.StatusOK {
			body, err := io.ReadAll(res.Body)
			if err != nil || !bytes.Equal(body, pngData) {
				t.Fatalf("avatar body did not match the object: %v", err)
			}
		}
	}
	check(uploadURL, http.StatusOK)
	objectClock.Store(time.Now().Add(time.Minute).Unix())
	check(uploadURL, http.StatusForbidden)
	if err := db.Model(&model.User{}).Where("id = ?", user.ID).Update("avatar", uploadURL).Error; err != nil {
		t.Fatal(err)
	}
	res, err := svc.UpdateProfile(ctx, connect.NewRequest(&zerxv1.UpdateProfileRequest{Avatar: uploadURL}))
	if err != nil {
		t.Fatal(err)
	}
	persisted, err := gorm.G[model.User](db).Where("id = ?", user.ID).First(ctx)
	if err != nil || persisted.Avatar != key {
		t.Fatalf("persisted avatar = %q, want object key: %v", persisted.Avatar, err)
	}
	check(res.Msg.GetAvatar(), http.StatusOK)
	me, err := svc.Me(ctx, connect.NewRequest(&zerxv1.MeRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	check(me.Msg.GetUser().GetAvatar(), http.StatusOK)
}
