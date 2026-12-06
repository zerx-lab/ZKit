// Package casbin enforces role-to-procedure policies stored in the shared DB.
package casbin

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/casbin/casbin/v3"
	"github.com/casbin/casbin/v3/model"
	gormadapter "github.com/casbin/gorm-adapter/v3"
	"gorm.io/gorm"
)

const modelText = `
[request_definition]
r = sub, obj
[policy_definition]
p = sub, obj
[policy_effect]
e = some(where (p.eft == allow))
[matchers]
m = r.sub == p.sub && r.obj == p.obj
`

// Enforcer checks the shared policy version before using a local snapshot.
// Writers update that version in the same transaction as their policy changes.
type Enforcer struct {
	db       *gorm.DB
	adapter  *gormadapter.Adapter
	reload   sync.Mutex
	snapshot atomic.Pointer[policySnapshot]
}

type policySnapshot struct {
	version int64
	enforce *casbin.SyncedEnforcer
}

// New initializes policy storage and loads its current snapshot.
func New(db *gorm.DB) (*Enforcer, error) {
	adapter, err := gormadapter.NewAdapterByDB(db)
	if err != nil {
		return nil, fmt.Errorf("casbin adapter: %w", err)
	}
	if err := initPolicyVersion(db); err != nil {
		return nil, fmt.Errorf("casbin policy version: %w", err)
	}

	e := &Enforcer{db: db, adapter: adapter}
	if _, err := e.currentSnapshot(context.Background()); err != nil {
		return nil, err
	}
	return e, nil
}

// Enforce reports whether any role grants procedure, using one snapshot for
// the entire decision. Failed version checks or reloads never use stale grants.
func (e *Enforcer) Enforce(ctx context.Context, roles []string, procedure string) (bool, error) {
	if len(roles) == 0 {
		return false, nil
	}
	snapshot, err := e.currentSnapshot(ctx)
	if err != nil {
		return false, err
	}
	for _, role := range roles {
		allowed, err := snapshot.enforce.Enforce(role, procedure)
		if err != nil || allowed {
			return allowed, err
		}
	}
	return false, nil
}

func (e *Enforcer) currentSnapshot(ctx context.Context) (*policySnapshot, error) {
	var row policyVersion
	if err := e.db.WithContext(ctx).Select("version").Take(&row, policyVersionID).Error; err != nil {
		return nil, fmt.Errorf("read Casbin policy version: %w", err)
	}
	if current := e.snapshot.Load(); current != nil && current.version >= row.Version {
		return current, nil
	}

	e.reload.Lock()
	defer e.reload.Unlock()
	if current := e.snapshot.Load(); current != nil && current.version >= row.Version {
		return current, nil
	}

	m, err := model.NewModelFromString(modelText)
	if err != nil {
		return nil, fmt.Errorf("casbin model: %w", err)
	}
	// A commit between the version read and this query can only make the
	// loaded rules newer. The older version then triggers another reload.
	if err := e.adapter.LoadPolicyCtx(ctx, m); err != nil {
		return nil, fmt.Errorf("load Casbin policy: %w", err)
	}
	enforcer, err := casbin.NewSyncedEnforcer(m)
	if err != nil {
		return nil, fmt.Errorf("casbin enforcer: %w", err)
	}
	current := &policySnapshot{version: row.Version, enforce: enforcer}
	e.snapshot.Store(current)
	return current, nil
}
