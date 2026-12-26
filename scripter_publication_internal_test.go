package pgmo

import "testing"

// CREATE PUBLICATION's FOR and WITH clauses: each member and each option that
// is not the server's default.
func TestPublicationClauses(t *testing.T) {
	all := Publication{Insert: true, Update: true, Delete: true, Truncate: true}
	for _, c := range []struct {
		p              Publication
		tables, except []*PublicationTable
		schemas        []string
		want           string
	}{
		{p: all, want: ""},
		{p: Publication{AllTables: true, Insert: true, Update: true, Delete: true, Truncate: true, GeneratedColumns: "none"}, want: "\n    FOR ALL TABLES"},
		{p: Publication{AllTables: true, AllSequences: true, Insert: true, Update: true, Delete: true, Truncate: true},
			except: []*PublicationTable{{Schema: "S s", Name: "t"}, {Schema: "a", Name: "u"}},
			want:   "\n    FOR ALL TABLES EXCEPT (TABLE ONLY \"S s\".t, TABLE ONLY a.u),\n        ALL SEQUENCES"},
		{p: Publication{AllSequences: true, Insert: true, Update: true, Delete: true, Truncate: true}, want: "\n    FOR ALL SEQUENCES"},
		{p: Publication{}, want: "\n    WITH (publish = '')"},
		{p: Publication{Insert: true, Truncate: true, ViaRoot: true, GeneratedColumns: "stored"},
			want: "\n    WITH (publish = 'insert, truncate', publish_via_partition_root = true, publish_generated_columns = stored)"},
		{p: all, tables: []*PublicationTable{{Schema: "S s", Name: "t"}, {Schema: "a", Name: "u", Columns: []string{"id", "My col"}, RowFilter: "(id > 0)"}},
			schemas: []string{"S s"},
			want:    "\n    FOR TABLE ONLY \"S s\".t,\n        TABLE ONLY a.u (id, \"My col\") WHERE ((id > 0)),\n        TABLES IN SCHEMA \"S s\""},
	} {
		if got := publicationMembers(&c.p, c.tables, c.except, c.schemas) + publicationOptions(&c.p); got != c.want {
			t.Errorf("%+v:\n%s\nwant\n%s", c.p, got, c.want)
		}
	}
}
