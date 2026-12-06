package service

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	zerxv1 "github.com/zerx-lab/zkit/gen/go/zerx/v1"
	"github.com/zerx-lab/zkit/gen/go/zerx/v1/zerxv1connect"
	"github.com/zerx-lab/zkit/internal/apispec"
	"github.com/zerx-lab/zkit/internal/casbin"
	"github.com/zerx-lab/zkit/internal/model"
)

// ApiService implements zerxv1connect.ApiServiceHandler.
type ApiService struct {
	db *gorm.DB
}

var _ zerxv1connect.ApiServiceHandler = (*ApiService)(nil)

// NewApiService constructs the API catalog handler.
func NewApiService(db *gorm.DB) *ApiService {
	return &ApiService{db: db}
}

func (s *ApiService) ListApis(ctx context.Context, _ *connect.Request[zerxv1.ListApisRequest]) (*connect.Response[zerxv1.ListApisResponse], error) {
	order := clause.OrderBy{Columns: []clause.OrderByColumn{
		{Column: clause.Column{Name: "group"}},
		{Column: clause.Column{Name: "procedure"}},
	}}
	apis, err := gorm.G[model.API](s.db, order).Find(ctx)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	out := make([]*zerxv1.Api, 0, len(apis))
	for i := range apis {
		out = append(out, toProtoAPI(apis[i]))
	}

	return connect.NewResponse(&zerxv1.ListApisResponse{Apis: out}), nil
}

func (s *ApiService) SyncApis(ctx context.Context, _ *connect.Request[zerxv1.SyncApisRequest]) (*connect.Response[zerxv1.SyncApisResponse], error) {
	procs := apispec.Procedures()
	live := make([]string, 0, len(procs))
	for _, p := range procs {
		live = append(live, p.Procedure)
	}

	var added, removed int32
	if err := casbin.UpdatePolicies(ctx, s.db, func(tx *gorm.DB) error {
		// Preserve admin edits on existing entries.
		var existing []string
		if err := tx.Model(&model.API{}).Pluck("procedure", &existing).Error; err != nil {
			return err
		}
		have := make(map[string]bool, len(existing))
		for _, procedure := range existing {
			have[procedure] = true
		}
		var newRows []model.API
		for _, p := range procs {
			if !have[p.Procedure] {
				newRows = append(newRows, model.API{
					Procedure: p.Procedure,
					Service:   p.Service,
					Method:    p.Method,
					Group:     shortServiceName(p.Service),
				})
			}
		}
		if len(newRows) > 0 {
			result := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&newRows)
			if result.Error != nil {
				return result.Error
			}
			added = int32(result.RowsAffected)
		}

		// Physically delete stale rows so their unique procedure keys are reusable.
		result := tx.Unscoped().Where("? NOT IN ?", clause.Column{Name: "procedure"}, live).Delete(&model.API{})
		if result.Error != nil {
			return result.Error
		}
		removed = int32(result.RowsAffected)
		return casbin.RemoveOrphanProcedures(tx, live)
	}); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return connect.NewResponse(&zerxv1.SyncApisResponse{Added: added, Removed: removed}), nil
}

func (s *ApiService) UpdateApi(ctx context.Context, req *connect.Request[zerxv1.UpdateApiRequest]) (*connect.Response[zerxv1.Api], error) {
	id := req.Msg.GetId()
	if _, err := gorm.G[model.API](s.db).Where("id = ?", id).First(ctx); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, connect.NewError(connect.CodeNotFound, errors.New("api not found"))
		}
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	updates := map[string]any{
		"description": req.Msg.GetDescription(),
		"group":       req.Msg.GetGroup(),
	}
	if err := s.db.WithContext(ctx).Model(&model.API{}).Where("id = ?", id).Updates(updates).Error; err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	a, err := gorm.G[model.API](s.db).Where("id = ?", id).First(ctx)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	return connect.NewResponse(toProtoAPI(a)), nil
}

func (s *ApiService) DeleteApi(ctx context.Context, req *connect.Request[zerxv1.DeleteApiRequest]) (*connect.Response[zerxv1.DeleteApiResponse], error) {
	if err := casbin.UpdatePolicies(ctx, s.db, func(tx *gorm.DB) error {
		a, err := gorm.G[model.API](tx).Where("id = ?", req.Msg.GetId()).First(ctx)
		if err != nil {
			return err
		}
		if err := tx.Unscoped().Delete(&a).Error; err != nil {
			return err
		}
		return casbin.RemoveProcedure(tx, a.Procedure)
	}); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, connect.NewError(connect.CodeNotFound, errors.New("api not found"))
		}
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	return connect.NewResponse(&zerxv1.DeleteApiResponse{}), nil
}

// shortServiceName returns the trailing dotted segment of a service name.
func shortServiceName(full string) string {
	for i := len(full) - 1; i >= 0; i-- {
		if full[i] == '.' {
			return full[i+1:]
		}
	}

	return full
}
