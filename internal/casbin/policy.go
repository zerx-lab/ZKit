package casbin

import (
	"context"
	"errors"

	gormadapter "github.com/casbin/gorm-adapter/v3"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const policyVersionID = 1

type policyVersion struct {
	ID      int   `gorm:"primaryKey;autoIncrement:false"`
	Version int64 `gorm:"not null"`
}

func (policyVersion) TableName() string { return "casbin_policy_version" }

func initPolicyVersion(db *gorm.DB) error {
	if err := db.AutoMigrate(&policyVersion{}); err != nil {
		return err
	}
	return db.Clauses(clause.OnConflict{DoNothing: true}).Create(&policyVersion{ID: policyVersionID}).Error
}

// UpdatePolicies serializes policy and catalog writers at the shared version
// row. The update must be the first write in the transaction, so SQLite also
// acquires its writer lock before any read. An error rolls back the version and
// all business data changes made by update.
func UpdatePolicies(ctx context.Context, db *gorm.DB, update func(tx *gorm.DB) error) error {
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&policyVersion{}).Where("id = ?", policyVersionID).
			UpdateColumn("version", gorm.Expr("version + 1"))
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errors.New("policy version row is missing")
		}
		return update(tx)
	})
}

// SetRoleProcedures replaces the role's policies inside UpdatePolicies.
func SetRoleProcedures(tx *gorm.DB, role string, procedures []string) error {
	if err := RemoveRole(tx, role); err != nil {
		return err
	}
	if len(procedures) == 0 {
		return nil
	}
	rules := make([]gormadapter.CasbinRule, 0, len(procedures))
	seen := make(map[string]struct{}, len(procedures))
	for _, procedure := range procedures {
		if _, exists := seen[procedure]; exists {
			continue
		}
		seen[procedure] = struct{}{}
		rules = append(rules, gormadapter.CasbinRule{Ptype: "p", V0: role, V1: procedure})
	}
	return tx.CreateInBatches(&rules, 100).Error
}

// GetRoleProcedures reads grants using the caller's database snapshot.
func GetRoleProcedures(db *gorm.DB, role string) ([]string, error) {
	var procedures []string
	err := db.Model(&gormadapter.CasbinRule{}).Where("ptype = ? AND v0 = ?", "p", role).
		Order("id").Pluck("v1", &procedures).Error
	return procedures, err
}

// RemoveRole deletes the role's grants inside UpdatePolicies.
func RemoveRole(tx *gorm.DB, role string) error {
	return tx.Where("ptype = ? AND v0 = ?", "p", role).Delete(&gormadapter.CasbinRule{}).Error
}

// RemoveProcedure deletes grants for the exact procedure inside UpdatePolicies.
func RemoveProcedure(tx *gorm.DB, procedure string) error {
	return tx.Where("ptype = ? AND "+exactProcedure(tx)+" = ?", "p", procedure).
		Delete(&gormadapter.CasbinRule{}).Error
}

// RemoveOrphanProcedures deletes grants outside the live procedure set inside UpdatePolicies.
func RemoveOrphanProcedures(tx *gorm.DB, live []string) error {
	q := tx.Where("ptype = ?", "p")
	if len(live) > 0 {
		q = q.Where(exactProcedure(tx)+" NOT IN ?", live)
	}
	return q.Delete(&gormadapter.CasbinRule{}).Error
}

// RemoveServices deletes grants within the exact /<service>/ namespaces inside
// UpdatePolicies, including old procedures absent from the API catalog.
func RemoveServices(tx *gorm.DB, services []string) error {
	for _, service := range services {
		prefix := "/" + service + "/"
		if err := tx.Where("ptype = ? AND SUBSTR("+exactProcedure(tx)+", 1, ?) = ?", "p", len(prefix), prefix).
			Delete(&gormadapter.CasbinRule{}).Error; err != nil {
			return err
		}
	}
	return nil
}

func exactProcedure(db *gorm.DB) string {
	if db.Name() == "mysql" {
		return "BINARY v1"
	}
	return "v1"
}
