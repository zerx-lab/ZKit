package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect"

	zerxv1 "github.com/zerx-lab/zkit/gen/go/zerx/v1"
	"github.com/zerx-lab/zkit/internal/audit"
	"github.com/zerx-lab/zkit/internal/auth"
	"github.com/zerx-lab/zkit/internal/model"
)

func TestSensitiveRPCsLeaveOperations(t *testing.T) {
	writer := &opLogWriter{queue: make(chan model.OperationLog, 2)}
	for _, name := range []string{"ResetPassword", "ActivateTotp", "DisableTotp", "DisableUserTotp", "RunJobNow", "InstallPlugin", "UninstallPlugin", "GetAccount", "PublishCatalog"} {
		t.Run(name, func(t *testing.T) {
			path := "/test.Management/" + name
			handler := connect.NewUnaryHandler(path, func(ctx context.Context, _ *connect.Request[zerxv1.MeRequest]) (*connect.Response[zerxv1.MeResponse], error) {
				if name == "PublishCatalog" {
					audit.Record(ctx, "catalog revision 3")
				}
				return connect.NewResponse(&zerxv1.MeResponse{}), nil
			}, connect.WithInterceptors(NewOperationLogInterceptor(writer)))
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				handler.ServeHTTP(w, r.WithContext(auth.WithClaims(r.Context(), &auth.Claims{UserID: 27})))
			}))
			t.Cleanup(srv.Close)
			client := connect.NewClient[zerxv1.MeRequest, zerxv1.MeResponse](srv.Client(), srv.URL+path)
			if _, err := client.CallUnary(t.Context(), connect.NewRequest(&zerxv1.MeRequest{})); err != nil {
				t.Fatal(err)
			}
			select {
			case entry := <-writer.queue:
				if name == "GetAccount" || entry.Procedure != path || entry.UserID != 27 || entry.Status != "ok" {
					t.Fatalf("unexpected operation: %+v", entry)
				}
			default:
				if name != "GetAccount" {
					t.Fatalf("successful %s was not audited", name)
				}
			}
		})
	}
}
