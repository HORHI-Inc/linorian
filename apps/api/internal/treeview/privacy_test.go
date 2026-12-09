package treeview

import (
	"strings"
	"testing"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/privacy"
)

// TestWithPrivacy проверяет подстановку условий скрытия живых в SQL: для роли,
// которая не видит живых, каждый маркер заменяется условием своего алиаса, а
// для tree_admin маркеры удаляются и запрос не упоминает living_status.
func TestWithPrivacy(t *testing.T) {
	policy := privacy.New()
	query := "SELECT 1 FROM person p /*privacy:p*/ JOIN person parent /*privacy:parent*/"
	aliases := []string{"p", "parent"}

	t.Run("живые скрыты", func(t *testing.T) {
		got := withPrivacy(query, policy, true, aliases...)
		for _, alias := range aliases {
			if !strings.Contains(got, policy.SQLCondition(alias)) {
				t.Fatalf("в запросе нет условия для %q: %s", alias, got)
			}
			if strings.Contains(got, privacyMarker(alias)) {
				t.Fatalf("маркер %q не подставлен: %s", alias, got)
			}
		}
	})

	t.Run("tree_admin видит живых", func(t *testing.T) {
		got := withPrivacy(query, policy, false, aliases...)
		if strings.Contains(got, "living_status") {
			t.Fatalf("в запросе для tree_admin появилось условие живых: %s", got)
		}
		for _, alias := range aliases {
			if strings.Contains(got, privacyMarker(alias)) {
				t.Fatalf("маркер %q не удалён: %s", alias, got)
			}
		}
	})
}

// TestPrivacySQL проверяет, что все три запроса пакета содержат маркеры живых
// и что после подстановки ни одного маркера не остаётся. Иначе условие
// фильтрации можно потерять при правке SQL и не заметить.
func TestPrivacySQL(t *testing.T) {
	policy := privacy.New()

	tests := []struct {
		name    string
		query   string
		aliases []string
	}{
		{"поиск", searchSQL, []string{"p"}},
		{"обход графа", graphCandidatesSQL, []string{"p", "parent", "child", "partner"}},
		{"узлы графа", nodesSQL, []string{"p"}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			hidden := withPrivacy(test.query, policy, true, test.aliases...)
			visible := withPrivacy(test.query, policy, false, test.aliases...)

			for _, alias := range test.aliases {
				if !strings.Contains(test.query, privacyMarker(alias)) {
					t.Fatalf("в исходном запросе нет маркера %q", alias)
				}
				if !strings.Contains(hidden, policy.SQLCondition(alias)) {
					t.Fatalf("скрытый запрос не содержит условие %q", alias)
				}
				if strings.Contains(visible, privacyMarker(alias)) {
					t.Fatalf("для tree_admin остался маркер %q", alias)
				}
			}
			wantConditions := 0
			for _, alias := range test.aliases {
				wantConditions += strings.Count(test.query, privacyMarker(alias))
			}
			if got := strings.Count(hidden, "living_status"); got != wantConditions {
				t.Fatalf("условий живых = %d, хотим %d: %s", got, wantConditions, hidden)
			}
			if strings.Contains(visible, "living_status") {
				t.Fatalf("для tree_admin запрос всё ещё фильтрует живых: %s", visible)
			}
		})
	}
}
