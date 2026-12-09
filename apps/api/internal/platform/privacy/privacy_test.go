package privacy

import (
	"testing"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
)

// TestHidesLiving проверяет правило для всех ролей матрицы authz и для
// неизвестной роли: живых видит только администратор дерева.
func TestHidesLiving(t *testing.T) {
	tests := []struct {
		name string
		role authz.Role
		want bool
	}{
		{"tree_admin видит живых", authz.RoleTreeAdmin, false},
		{"editor не видит живых", authz.RoleEditor, true},
		{"researcher не видит живых", authz.RoleResearcher, true},
		{"viewer не видит живых", authz.RoleViewer, true},
		{"пустая роль закрыта", authz.Role(""), true},
		{"неизвестная роль закрыта", authz.Role("owner"), true},
	}

	policy := New()
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := policy.HidesLiving(test.role); got != test.want {
				t.Fatalf("HidesLiving(%q) = %t, хотим %t", test.role, got, test.want)
			}
		})
	}
}

// TestSQLCondition проверяет точный вид SQL-условия: оно дописывается к
// запросу через AND и скрывает только живой статус, оставляя unknown.
func TestSQLCondition(t *testing.T) {
	policy := New()
	tests := map[string]string{
		"p":      " AND (p.living_status <> 'living')",
		"parent": " AND (parent.living_status <> 'living')",
	}
	for alias, want := range tests {
		if got := policy.SQLCondition(alias); got != want {
			t.Fatalf("SQLCondition(%q) = %q, хотим %q", alias, got, want)
		}
	}
}
