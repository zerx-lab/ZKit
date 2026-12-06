package storage

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/s3utils"
)

// S3 stores blobs in an S3-compatible bucket via the minio client.
type S3 struct {
	client        *minio.Client
	bucket        string
	publicBaseURL string
}

// Save uploads the reader to the bucket.
func (s *S3) Save(ctx context.Context, key string, r io.Reader, size int64, contentType string) error {
	if _, err := s.client.PutObject(ctx, s.bucket, key, r, size, minio.PutObjectOptions{ContentType: contentType}); err != nil {
		return fmt.Errorf("put object: %w", err)
	}

	return nil
}

// Delete removes the object from the bucket.
func (s *S3) Delete(ctx context.Context, key string) error {
	if err := s.client.RemoveObject(ctx, s.bucket, key, minio.RemoveObjectOptions{}); err != nil {
		return fmt.Errorf("remove object: %w", err)
	}

	return nil
}

// PublicURL returns the configured public base URL for key, or "" when unset.
func (s *S3) PublicURL(key string) string {
	if s.publicBaseURL != "" {
		return s.publicBaseURL + "/" + key
	}

	return ""
}

// ObjectKey recognizes public and presigned URLs for this bucket. Signatures
// can be expired: callers must authorize the resulting object key separately.
func (s *S3) ObjectKey(u *url.URL) (string, bool) {
	if s.publicBaseURL != "" {
		if base, err := url.Parse(s.publicBaseURL); err == nil &&
			strings.EqualFold(u.Host, base.Host) && u.Scheme == base.Scheme {
			if key, ok := strings.CutPrefix(u.Path, strings.TrimSuffix(base.Path, "/")+"/"); ok {
				return key, true
			}
		}
	}
	endpoint := s.client.EndpointURL()
	if u.Scheme != endpoint.Scheme {
		return "", false
	}
	if matchesS3Endpoint(*u, *endpoint) {
		return strings.CutPrefix(u.Path, "/"+s.bucket+"/")
	}
	if host, ok := strings.CutPrefix(strings.ToLower(u.Host), s.bucket+"."); ok {
		if matchesS3Endpoint(url.URL{Scheme: u.Scheme, Host: host}, *endpoint) {
			return strings.CutPrefix(u.Path, "/")
		}
	}
	return "", false
}

func matchesS3Endpoint(candidate, endpoint url.URL) bool {
	if strings.EqualFold(candidate.Host, endpoint.Host) {
		return true
	}
	if s3utils.IsAmazonEndpoint(endpoint) && s3utils.IsAmazonEndpoint(candidate) {
		return true
	}
	// MinIO strips explicit default ports from presigned URLs.
	defaultPort := endpoint.Scheme == "http" && endpoint.Port() == "80" || endpoint.Scheme == "https" && endpoint.Port() == "443"
	return defaultPort && candidate.Port() == "" && strings.EqualFold(candidate.Hostname(), endpoint.Hostname())
}

// Open streams the object for reading along with its last-modified time.
func (s *S3) Open(ctx context.Context, key string) (io.ReadSeekCloser, time.Time, error) {
	o, err := s.client.GetObject(ctx, s.bucket, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, time.Time{}, fmt.Errorf("get object: %w", err)
	}
	st, err := o.Stat()
	if err != nil {
		_ = o.Close()
		return nil, time.Time{}, fmt.Errorf("stat object: %w", err)
	}

	return o, st.LastModified, nil
}

// Presign returns a time-limited presigned GET URL for key.
func (s *S3) Presign(ctx context.Context, key string, ttl time.Duration) (string, error) {
	u, err := s.client.PresignedGetObject(ctx, s.bucket, key, ttl, nil)
	if err != nil {
		return "", fmt.Errorf("presign object: %w", err)
	}

	return u.String(), nil
}
