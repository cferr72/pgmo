package pgmo

import (
	"slices"
	"testing"
)

// The privileges of an object made again are written from what its creator's
// default privileges give it: the database-wide entry in place of the
// hard-wired default, a schema's on top. Kinds without an entry are written
// from the hard-wired default.
func TestPrivilegesOverDefaults(t *testing.T) {
	g := func(grantee string, p Privilege) PrivilegeGrant {
		return PrivilegeGrant{Grantee: grantee, Privilege: p}
	}
	inSchema := DefaultPrivileges{Role: "me", Schema: "app", ObjectType: DefaultPrivilegeFunctions,
		Grants: []PrivilegeGrant{g("ro", PrivilegeExecute)}}
	wide := DefaultPrivileges{Role: "me", ObjectType: DefaultPrivilegeFunctions, Grants: []PrivilegeGrant{g("me", PrivilegeExecute)}}
	hardWired := []PrivilegeGrant{g("", PrivilegeExecute), g("own", PrivilegeExecute)}
	const on = "FUNCTION app.f()"
	for _, tc := range []struct {
		what      string
		defaults  []DefaultPrivileges
		kind      SecurableKind
		grants    []PrivilegeGrant
		isDefault bool
		want      []string
	}{
		{"none", nil, SecurableFunction, hardWired, true, nil},
		{"a schema's, never granted", []DefaultPrivileges{inSchema}, SecurableFunction, hardWired, true,
			[]string{"REVOKE EXECUTE ON " + on + " FROM ro"}},
		{"a schema's, held", []DefaultPrivileges{inSchema}, SecurableProcedure, append(slices.Clone(hardWired), g("ro", PrivilegeExecute)), false, nil},
		{"database-wide, PUBLIC's kept", []DefaultPrivileges{wide}, SecurableFunction, hardWired, true,
			[]string{"GRANT EXECUTE ON " + on + " TO PUBLIC"}},
		{"both", []DefaultPrivileges{wide, inSchema}, SecurableFunction, []PrivilegeGrant{g("own", PrivilegeExecute)}, false,
			[]string{"REVOKE EXECUTE ON " + on + " FROM ro"}},
		{"another kind's", []DefaultPrivileges{inSchema}, SecurableType, []PrivilegeGrant{g("own", PrivilegeUsage)}, false,
			[]string{"REVOKE ALL ON " + on + " FROM PUBLIC"}},
	} {
		sc := NewScripter((&Server{version: PostgreSQL18}).DatabaseRef("d"), DefaultScriptOptions())
		sc.defaults = tc.defaults
		if got := sc.privileges(on, tc.kind, "own", tc.grants, tc.isDefault); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %q, want %q", tc.what, got, tc.want)
		}
		sc.opts.IncludePrivileges = false
		if got := sc.privileges(on, tc.kind, "own", tc.grants, tc.isDefault); got != nil {
			t.Errorf("%s, without privileges: %q", tc.what, got)
		}
	}
}
