package pgmo

import (
	"slices"
	"testing"
)

// What a grantee lost since the start is revoked and what it gained granted,
// each privilege apart: the rest of the starting ACL is there already.
func TestStartingACLStatements(t *testing.T) {
	g := func(grantee string, p Privilege, grantable bool) PrivilegeGrant {
		return PrivilegeGrant{Grantee: grantee, Privilege: p, Grantable: grantable}
	}
	for _, tc := range []struct {
		what string
		acl  startingACL
		want []string
	}{
		{"revoked from PUBLIC", startingACL{on: "FUNCTION pg_catalog.pg_sleep(double precision)",
			was: []PrivilegeGrant{g("own", PrivilegeExecute, false), g("", PrivilegeExecute, false)},
			is:  []PrivilegeGrant{g("own", PrivilegeExecute, false)}},
			[]string{"REVOKE EXECUTE ON FUNCTION pg_catalog.pg_sleep(double precision) FROM PUBLIC"}},
		{"granted beside what it had", startingACL{on: "TABLE ext.v",
			was: []PrivilegeGrant{g("R r", PrivilegeSelect, false), g("R r", PrivilegeInsert, false)},
			is:  []PrivilegeGrant{g("R r", PrivilegeSelect, false), g("R r", PrivilegeUpdate, false), g("b", PrivilegeSelect, true)}},
			[]string{`REVOKE INSERT ON TABLE ext.v FROM "R r"`, `GRANT UPDATE ON TABLE ext.v TO "R r"`, "GRANT SELECT ON TABLE ext.v TO b WITH GRANT OPTION"}},
		{"grant options", startingACL{on: "TABLE ext.v",
			was: []PrivilegeGrant{g("a", PrivilegeSelect, true), g("b", PrivilegeSelect, false)},
			is:  []PrivilegeGrant{g("a", PrivilegeSelect, false), g("b", PrivilegeSelect, true)}},
			[]string{"REVOKE GRANT OPTION FOR SELECT ON TABLE ext.v FROM a", "GRANT SELECT ON TABLE ext.v TO b WITH GRANT OPTION"}},
		{"a column", startingACL{on: "TABLE pg_catalog.pg_authid", column: "Rol n", is: []PrivilegeGrant{g("a", PrivilegeSelect, false), g("a", PrivilegeUpdate, false)}},
			[]string{`GRANT SELECT ("Rol n"), UPDATE ("Rol n") ON TABLE pg_catalog.pg_authid TO a`}},
		{"the same in another order", startingACL{on: "TABLE ext.v",
			was: []PrivilegeGrant{g("a", PrivilegeSelect, false), g("b", PrivilegeSelect, false)},
			is:  []PrivilegeGrant{g("b", PrivilegeSelect, false), g("a", PrivilegeSelect, false)}}, nil},
	} {
		if got := tc.acl.statements(); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %q, want %q", tc.what, got, tc.want)
		}
	}
}

// DEPENDS ON EXTENSION is written with the item creating the object; an index
// or trigger none creates has an item of its own, after its relation, what
// makes it and the extension.
func TestDependOnExtensions(t *testing.T) {
	addr := func(catalog string, oid OID) ObjectAddress { return ObjectAddress{Catalog: catalog, OID: oid} }
	b := &dbScript{g: &orderGraph{}, byAddr: map[ObjectAddress]int{}, owner: map[ObjectAddress]ObjectAddress{},
		parts: map[ObjectAddress]orderPartRow{}}
	ext := b.put(addr("pg_extension", 20000), item(ScriptedExtension, rankExtension, "", "e", "e", "extension e", nil))
	fn := b.put(addr("pg_proc", 20001), item(ScriptedFunction, rankFunction, "s", "f", "f()", "function s.f()", nil))
	tbl := b.put(addr("pg_class", 20002), item(ScriptedTable, rankTable, "s", "p1", "p1", "table s.p1", nil))
	trg := b.put(addr("pg_trigger", 20003), item(ScriptedTrigger, rankTrigger, "s", "t", "t", "trigger t on s.p", nil))
	// p1's copy of the partitioned table's trigger t.
	b.fold([]orderEdgeRow{{addr("pg_trigger", 20004), addr("pg_trigger", 20003), "P"}},
		[]orderPartRow{{part: addr("pg_trigger", 20004), owner: addr("pg_class", 20002)}})
	b.dependOnExtensions([]extensionDependency{
		{addr("pg_proc", 20001), addr("pg_extension", 20000), "f", "ALTER FUNCTION s.f() DEPENDS ON EXTENSION e"},
		{addr("pg_trigger", 20004), addr("pg_extension", 20000), "t", "ALTER TRIGGER t on s.p1 DEPENDS ON EXTENSION e"},
		{addr("pg_class", 29999), addr("pg_extension", 20000), "gone", "ALTER INDEX s.gone DEPENDS ON EXTENSION e"},
	})
	if got := b.g.items[fn].after; !slices.Equal(got, []string{"ALTER FUNCTION s.f() DEPENDS ON EXTENSION e"}) {
		t.Errorf("the function's item: %q", got)
	}
	if len(b.g.items) != 5 {
		t.Fatalf("%d items, want the four and the copy's", len(b.g.items))
	}
	own := b.g.items[4]
	if sql, err := own.gen(); err != nil || sql != "ALTER TRIGGER t on s.p1 DEPENDS ON EXTENSION e;\n" || own.obj.Kind != ScriptedTrigger || own.obj.Table != "p1" {
		t.Errorf("the copy's item %+v: %q, %v", own.obj, sql, err)
	}
	for what, i := range map[string]int{"extension": ext, "table": tbl, "trigger": trg} {
		if !slices.Contains(b.g.dependents[i], 4) {
			t.Errorf("the copy's item does not follow the %s", what)
		}
	}
}
