package service

import (
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/zerx-lab/zkit/internal/model"
)

// UsersQuery builds the ordered user query shared by the RPC list and XLSX export.
func UsersQuery(db *gorm.DB, keyword string) gorm.ChainInterface[model.User] {
	q := gorm.G[model.User](db).Order("id ASC")
	if keyword != "" {
		like := "%" + keyword + "%"
		q = q.Where("name LIKE ? OR email LIKE ?", like, like)
	}
	return q
}

// OperationLogFilter describes filters common to operation and error logs.
type OperationLogFilter struct {
	Keyword    string
	Status     string
	Method     string
	StartAt    string
	EndAt      string
	ErrorsOnly bool
}

// OperationLogsQuery builds the ordered operation or error log query.
func OperationLogsQuery(db *gorm.DB, filter OperationLogFilter) gorm.ChainInterface[model.OperationLog] {
	q := gorm.G[model.OperationLog](db).Order("id DESC")
	if filter.ErrorsOnly {
		q = q.Where("status <> ?", "ok")
	}
	if filter.Keyword != "" {
		like := "%" + filter.Keyword + "%"
		q = q.Where("? LIKE ? OR user_email LIKE ?", clause.Column{Name: "procedure"}, like, like)
	}
	if filter.Status != "" {
		q = q.Where("status = ?", filter.Status)
	}
	if filter.Method != "" {
		q = q.Where("method = ?", filter.Method)
	}
	return withCreatedAt(q, filter.StartAt, filter.EndAt)
}

// LoginLogFilter describes the search, time range and outcome of login attempts.
type LoginLogFilter struct {
	Keyword string
	StartAt string
	EndAt   string
	Success int32 // 1 = success, 2 = failure, otherwise both.
}

// LoginLogsQuery builds the ordered login log query.
func LoginLogsQuery(db *gorm.DB, filter LoginLogFilter) gorm.ChainInterface[model.LoginLog] {
	q := gorm.G[model.LoginLog](db).Order("id DESC")
	if filter.Keyword != "" {
		like := "%" + filter.Keyword + "%"
		q = q.Where("email LIKE ? OR ip LIKE ?", like, like)
	}
	switch filter.Success {
	case 1:
		q = q.Where("success = ?", true)
	case 2:
		q = q.Where("success = ?", false)
	}
	return withCreatedAt(q, filter.StartAt, filter.EndAt)
}

func withCreatedAt[T any](q gorm.ChainInterface[T], startAt, endAt string) gorm.ChainInterface[T] {
	if t, err := time.Parse(time.RFC3339, startAt); err == nil {
		q = q.Where("created_at >= ?", t)
	}
	if t, err := time.Parse(time.RFC3339, endAt); err == nil {
		q = q.Where("created_at <= ?", t)
	}
	return q
}
