//go:build livedb

package pgmo

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// membersQuery is every member of every operator family, but its OID and owner
// class: what a replay must keep.
const membersQuery = `SELECT pg_catalog.pg_describe_object('pg_catalog.pg_amop'::pg_catalog.regclass, oid, 0) FROM pg_catalog.pg_amop
	UNION ALL SELECT pg_catalog.pg_describe_object('pg_catalog.pg_amproc'::pg_catalog.regclass, oid, 0) FROM pg_catalog.pg_amproc
	ORDER BY 1`

// TestLiveOperatorClasses: the listings hold every class and family, and every
// member of each family is a class's or loose, initdb's included.
func TestLiveOperatorClasses(t *testing.T) {
	l := newLiveScripter(t)
	l.exec(l.conn, `CREATE EXTENSION btree_gist`)
	d := l.s.DatabaseRef(l.db)
	families, err := d.OperatorFamilies(l.ctx, ObjectFilter{})
	if err != nil {
		t.Fatal(err)
	}
	classes, err := d.OperatorClasses(l.ctx, ObjectFilter{})
	if err != nil {
		t.Fatal(err)
	}
	ops, fns, loose := map[OID]bool{}, map[OID]bool{}, 0
	for _, f := range families {
		loose += len(f.Operators) + len(f.Functions)
		for _, m := range f.Operators {
			ops[m.OID] = true
		}
		for _, m := range f.Functions {
			fns[m.OID] = true
		}
	}
	for _, c := range classes {
		// Every class but one sharing another's family and type has support
		// functions; a GiST or GIN one of an extension no operators.
		if len(c.Functions) == 0 {
			t.Errorf("%s has no support function", c.Signature())
		}
		for _, m := range c.Operators {
			ops[m.OID] = true
		}
		for _, m := range c.Functions {
			fns[m.OID] = true
		}
	}
	for what, n := range map[string]int{"pg_opfamily": len(families), "pg_opclass": len(classes), "pg_amop": len(ops), "pg_amproc": len(fns)} {
		if want := int(l.oid(`SELECT pg_catalog.count(*)::pg_catalog.oid FROM pg_catalog.` + what)); n != want {
			t.Errorf("%d of %s's %d", n, what, want)
		}
	}
	if loose == 0 {
		t.Error("no loose member: btree's integer_ops has cross-type ones")
	}

	c, err := d.OperatorClassByName(l.ctx, "pg_catalog", "int4_ops", "btree")
	if err != nil || !c.IsSystem || !c.Default || c.Family != (ObjectName{"pg_catalog", "integer_ops"}) || len(c.Operators) != 5 ||
		c.Operators[0].Signature() != "pg_catalog.< (integer, integer)" || c.Functions[0].FunctionSignature() != "pg_catalog.btint4cmp(integer, integer)" {
		t.Errorf("int4_ops = %+v, %v", c, err)
	}
	if _, err := d.OperatorClassByName(l.ctx, "pg_catalog", "int4_ops", "gin"); !errors.Is(err, ErrNotFound) {
		t.Errorf("int4_ops USING gin: %v, want ErrNotFound", err)
	}
}

// TestLiveScriptOperatorClasses: what pg_dump cannot restore, or loses, comes
// back: a family whose loose member is over a range type of one of its own
// classes, and members added to a family of initdb's and to an extension's. What an extension's
// script added is left to it, in a replay run as one transaction too.
func TestLiveScriptOperatorClasses(t *testing.T) {
	l := newLiveScripter(t)
	l.exec(l.conn,
		`CREATE EXTENSION btree_gist`,
		`CREATE SCHEMA s`,
		`CREATE OPERATOR CLASS s.c FOR TYPE integer USING btree AS OPERATOR 1 <, OPERATOR 2 <=, OPERATOR 3 =, OPERATOR 4 >=, OPERATOR 5 >, FUNCTION 1 btint4cmp(integer, integer)`,
		`CREATE TYPE s.r AS RANGE (SUBTYPE = integer, SUBTYPE_OPCLASS = s.c)`,
		`CREATE FUNCTION s.lt(s.r, integer) RETURNS boolean LANGUAGE sql IMMUTABLE AS 'SELECT true'`,
		`CREATE OPERATOR s.<<< (FUNCTION = s.lt, LEFTARG = s.r, RIGHTARG = integer)`,
		`ALTER OPERATOR FAMILY s.c USING btree ADD OPERATOR 1 s.<<< (s.r, integer)`,
		`ALTER OPERATOR FAMILY pg_catalog.integer_ops USING btree ADD OPERATOR 1 s.<<< (s.r, integer)`,
		`ALTER OPERATOR FAMILY public.gist_int4_ops USING gist ADD OPERATOR 1 s.<<< (s.r, integer)`,
		// Members over an extension's and over built-in operators, and
		// extensions that added some of their own.
		`CREATE EXTENSION citext`,
		`CREATE EXTENSION btree_gin`,
		`ALTER OPERATOR FAMILY public.gist_int4_ops USING gist ADD OPERATOR 1 < (integer, bigint), FUNCTION 1 (integer, bigint) public.gbt_int4_consistent(internal, integer, smallint, oid, internal)`,
		`ALTER OPERATOR FAMILY pg_catalog.integer_ops USING hash ADD OPERATOR 1 public.= (public.citext, public.citext)`,
		`CREATE OPERATOR CLASS s.b FOR TYPE box USING gist FAMILY point_ops AS OPERATOR 1 && (box, box), FUNCTION 1 gist_box_consistent(internal, box, smallint, oid, internal)`,
	)
	members := func() []string {
		t.Helper()
		// The description follows the search_path, which a replay sets.
		l.exec(l.conn, `SET search_path = pg_catalog, pg_temp`)
		rows, err := l.conn.Query(l.ctx, membersQuery)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var s string
			if err := rows.Scan(&s); err != nil {
				t.Fatal(err)
			}
			out = append(out, s)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}
	want := members()
	before := l.scriptDatabase(DefaultScriptOptions(), ObjectScriptOptions{})
	beforeSQL, order := byLabel(t, before)
	var added []string
	for _, o := range before.Objects {
		if o.Kind == ScriptedOperatorFamilyMembers {
			added = append(added, o.Label)
		}
		if o.Note != "" {
			t.Errorf("%s: %s", o.Label, o.Note)
		}
	}
	slices.Sort(added)
	if wantAdded := []string{"members of operator family pg_catalog.integer_ops USING btree",
		"members of operator family pg_catalog.integer_ops USING hash", "members of operator family pg_catalog.point_ops USING gist",
		"members of operator family public.gist_int4_ops USING gist", "members of operator family s.c USING btree"}; !slices.Equal(added, wantAdded) || len(before.Warnings) != 0 {
		t.Errorf("members added to %q, want %q; warnings %q", added, wantAdded, before.Warnings)
	}
	bare := DefaultScriptOptions()
	bare.SchemaQualify = false
	scripts := []string{before.String(), l.scriptDatabase(bare, ObjectScriptOptions{}).String()}
	for i, script := range scripts {
		l.recreate()
		l.exec(l.conn, script)
		if got := members(); !slices.Equal(got, want) {
			t.Errorf("script %d: %d members after replay, want %d", i, len(got), len(want))
		}
		after, afterOrder := byLabel(t, l.scriptDatabase(DefaultScriptOptions(), ObjectScriptOptions{}))
		if !slices.Equal(afterOrder, order) {
			t.Errorf("script %d: order after replay\n%q\nwant\n%q", i, afterOrder, order)
		}
		for lb, sql := range beforeSQL {
			if after[lb] != sql {
				t.Errorf("script %d: %s after replay\n%s\nwant\n%s", i, lb, after[lb], sql)
			}
		}
	}

	// One object's own script, run in place.
	opts := DefaultScriptOptions()
	opts.Verb = ScriptDropAndCreate
	sc := NewScripter(l.s.DatabaseRef(l.db), opts)
	class, err := sc.ScriptOperatorClass(l.ctx, "s", "b", "gist")
	if err != nil || !strings.HasPrefix(class, "DROP OPERATOR CLASS s.b USING gist;\n") {
		t.Fatalf("class: %v\n%s", err, class)
	}
	l.exec(l.conn, class)
	l.exec(l.conn, `CREATE OPERATOR FAMILY s.f USING hash`, `ALTER OPERATOR FAMILY s.f USING hash ADD OPERATOR 1 = (integer, bigint)`)
	want = members()
	family, err := sc.ScriptOperatorFamily(l.ctx, "s", "f", "hash")
	if err != nil {
		t.Fatal(err)
	}
	l.exec(l.conn, family)
	if got := members(); !slices.Equal(got, want) {
		t.Errorf("%d members after DROP and CREATE, want %d", len(got), len(want))
	}
}
