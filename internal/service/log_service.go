package service

import (
	"context"
	"time"

	"connectrpc.com/connect"
	"gorm.io/gorm"

	zerxv1 "github.com/zerx-lab/zkit/gen/go/zerx/v1"
	"github.com/zerx-lab/zkit/gen/go/zerx/v1/zerxv1connect"
	"github.com/zerx-lab/zkit/internal/model"
)

// LogService implements zerxv1connect.LogServiceHandler.
type LogService struct {
	db *gorm.DB
}

var _ zerxv1connect.LogServiceHandler = (*LogService)(nil)

// NewLogService constructs the log handler.
func NewLogService(db *gorm.DB) *LogService {
	return &LogService{db: db}
}

func (s *LogService) ListOperationLogs(ctx context.Context, req *connect.Request[zerxv1.ListOperationLogsRequest]) (*connect.Response[zerxv1.ListOperationLogsResponse], error) {
	logs, total, err := s.queryOperation(ctx, req.Msg.GetPage(), OperationLogFilter{
		Keyword: req.Msg.GetKeyword(),
		Status:  req.Msg.GetStatus(),
		Method:  req.Msg.GetMethod(),
		StartAt: req.Msg.GetStartAt(),
		EndAt:   req.Msg.GetEndAt(),
	})
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	return connect.NewResponse(&zerxv1.ListOperationLogsResponse{Logs: logs, Total: total}), nil
}

func (s *LogService) ListErrorLogs(ctx context.Context, req *connect.Request[zerxv1.ListErrorLogsRequest]) (*connect.Response[zerxv1.ListErrorLogsResponse], error) {
	logs, total, err := s.queryOperation(ctx, req.Msg.GetPage(), OperationLogFilter{
		Keyword:    req.Msg.GetKeyword(),
		Status:     req.Msg.GetStatus(),
		Method:     req.Msg.GetMethod(),
		StartAt:    req.Msg.GetStartAt(),
		EndAt:      req.Msg.GetEndAt(),
		ErrorsOnly: true,
	})
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	return connect.NewResponse(&zerxv1.ListErrorLogsResponse{Logs: logs, Total: total}), nil
}

func (s *LogService) queryOperation(ctx context.Context, page *zerxv1.PageRequest, filter OperationLogFilter) ([]*zerxv1.OperationLog, int64, error) {
	_, ps, offset := normalizePage(page.GetPage(), page.GetPageSize())
	q := OperationLogsQuery(s.db, filter)

	total, err := q.Count(ctx, "id")
	if err != nil {
		return nil, 0, err
	}

	rows, err := q.Limit(ps).Offset(offset).Find(ctx)
	if err != nil {
		return nil, 0, err
	}

	out := make([]*zerxv1.OperationLog, 0, len(rows))
	for i := range rows {
		out = append(out, toProtoOperationLog(rows[i]))
	}

	return out, total, nil
}

func (s *LogService) ListLoginLogs(ctx context.Context, req *connect.Request[zerxv1.ListLoginLogsRequest]) (*connect.Response[zerxv1.ListLoginLogsResponse], error) {
	_, ps, offset := normalizePage(req.Msg.GetPage().GetPage(), req.Msg.GetPage().GetPageSize())

	q := LoginLogsQuery(s.db, LoginLogFilter{
		Keyword: req.Msg.GetKeyword(),
		StartAt: req.Msg.GetStartAt(),
		EndAt:   req.Msg.GetEndAt(),
		Success: req.Msg.GetSuccess(),
	})

	total, err := q.Count(ctx, "id")
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	rows, err := q.Limit(ps).Offset(offset).Find(ctx)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	out := make([]*zerxv1.LoginLog, 0, len(rows))
	for i := range rows {
		out = append(out, toProtoLoginLog(rows[i]))
	}

	return connect.NewResponse(&zerxv1.ListLoginLogsResponse{Logs: out, Total: total}), nil
}

func (s *LogService) CleanLogs(ctx context.Context, req *connect.Request[zerxv1.CleanLogsRequest]) (*connect.Response[zerxv1.CleanLogsResponse], error) {
	days := req.Msg.GetDays()
	if days < 0 {
		days = 0
	}
	cutoff := time.Now().AddDate(0, 0, -int(days))

	var res *gorm.DB
	switch req.Msg.GetType() {
	case zerxv1.LogType_LOG_TYPE_LOGIN:
		res = s.db.WithContext(ctx).Where("created_at < ?", cutoff).Delete(&model.LoginLog{})
	default:
		res = s.db.WithContext(ctx).Where("created_at < ?", cutoff).Delete(&model.OperationLog{})
	}
	if res.Error != nil {
		return nil, connect.NewError(connect.CodeInternal, res.Error)
	}

	return connect.NewResponse(&zerxv1.CleanLogsResponse{Removed: res.RowsAffected}), nil
}
