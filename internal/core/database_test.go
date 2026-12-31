package core

import "testing"

func TestSQLNames(t *testing.T) {
	for _, name := range []string{"app", "shop_2"} {
		if err := checkSQLName("database", name); err != nil {
			t.Errorf("%q: %v", name, err)
		}
	}
	for _, name := range []string{"", "2x", "Shop", `a"b`, "a b", "a;drop", "a-b", "postgres", "public", "pg_x", "template1"} {
		if checkSQLName("database", name) == nil {
			t.Errorf("%q was accepted", name)
		}
	}
}
