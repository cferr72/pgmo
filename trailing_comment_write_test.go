package pgmo_test

import (
	"context"
	"strings"
	"testing"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgmotest"
)

// SQL the caller wrote that ends in a -- comment does not swallow what the
// statement writes after it: the server would run the rest-less statement
// without an error. Each want is what follows the comment.
func TestTrailingCommentKeepsTheRest(t *testing.T) {
	d := pgmotest.New(t).Server().DatabaseRef("app")
	table := d.TableRef("s", "t")
	domain := d.DomainRef("s", "dm")
	policy := d.PolicyRef("s", "t", "p")
	const c = " -- why"
	cases := []struct {
		name  string
		write func(ctx context.Context) error
		wants []string
	}{
		{"view", func(ctx context.Context) error {
			_, err := d.CreateView(ctx, pgmo.CreateViewRequest{Schema: "s", Name: "v", Query: "SELECT 1 AS a" + c, CheckOption: pgmo.CheckOptionCascaded})
			return err
		}, []string{" WITH CASCADED CHECK OPTION"}},
		{"materialized view", func(ctx context.Context) error {
			_, err := d.CreateMaterializedView(ctx, pgmo.CreateMaterializedViewRequest{Schema: "s", Name: "m", Query: "SELECT 1 AS a" + c, NoData: true})
			return err
		}, []string{" WITH NO DATA"}},
		{"domain", func(ctx context.Context) error {
			_, err := d.CreateDomain(ctx, pgmo.CreateDomainRequest{Schema: "s", Name: "dm", BaseType: "integer" + c, Default: "1" + c, NotNull: true,
				Constraints: []pgmo.DomainConstraintSpec{{Name: "pos", Check: "VALUE > 0" + c}}})
			return err
		}, []string{" DEFAULT 1", " NOT NULL CONSTRAINT pos CHECK (VALUE > 0", ")"}},
		{"domain constraint", func(ctx context.Context) error {
			return domain.AddConstraint(ctx, pgmo.DomainConstraintSpec{Check: "VALUE > 0" + c, NotValid: true})
		}, []string{") NOT VALID"}},
		{"table", func(ctx context.Context) error {
			_, err := d.CreateTable(ctx, pgmo.CreateTableRequest{Schema: "s", Name: "t", Tablespace: "fast", PartitionBy: "RANGE (a)" + c,
				Columns: []pgmo.ColumnSpec{{Name: "a", Type: "integer" + c, Default: "0" + c, NotNull: true},
					{Name: "g", Type: "integer", Generated: pgmo.GeneratedStored, GenerationExpression: "a + 1" + c}},
				Constraints: []pgmo.ConstraintSpec{{Kind: pgmo.ConstraintCheck, Check: "a > 0" + c}, {Kind: pgmo.ConstraintExclusion, Exclude: "USING gist (a WITH =)" + c, Deferrable: true}}})
			return err
		}, []string{" DEFAULT 0", " NOT NULL, g integer GENERATED ALWAYS AS (a + 1", ") STORED, CHECK (a > 0", "), EXCLUDE USING gist (a WITH =)", " DEFERRABLE) PARTITION BY RANGE (a)", " TABLESPACE fast"}},
		{"partition", func(ctx context.Context) error {
			_, err := d.CreateTable(ctx, pgmo.CreateTableRequest{Schema: "s", Name: "t1", PartitionOf: pgmo.ObjectName{Schema: "s", Name: "t"}, PartitionBound: "DEFAULT" + c, Tablespace: "fast"})
			return err
		}, []string{" TABLESPACE fast"}},
		{"add column", func(ctx context.Context) error {
			return table.AddColumn(ctx, pgmo.ColumnSpec{Name: "b", Type: "integer", Default: "0" + c, NotNull: true})
		}, []string{" NOT NULL"}},
		{"alter column", func(ctx context.Context) error {
			return table.AlterColumn(ctx, "b", pgmo.ColumnChanges{Type: "bigint" + c, Using: "b::bigint" + c, Default: new("0" + c), NotNull: new(true)})
		}, []string{" USING b::bigint", ", ALTER COLUMN b SET DEFAULT 0", ", ALTER COLUMN b SET NOT NULL"}},
		{"composite type", func(ctx context.Context) error {
			_, err := d.CreateCompositeType(ctx, pgmo.CreateCompositeTypeRequest{Schema: "s", Name: "ct", Attributes: []pgmo.TypeAttributeSpec{{Name: "a", Type: "integer" + c}, {Name: "b", Type: "text"}}})
			return err
		}, []string{", b text)"}},
		{"range type", func(ctx context.Context) error {
			_, err := d.CreateRangeType(ctx, pgmo.CreateRangeTypeRequest{Schema: "s", Name: "r", Subtype: "integer" + c})
			return err
		}, []string{")"}},
		{"index", func(ctx context.Context) error {
			return table.CreateIndex(ctx, pgmo.CreateIndexRequest{Name: "i", Columns: []pgmo.IndexColumn{{Expression: "a + 1" + c, Descending: true}}})
		}, []string{") DESC)"}},
		{"policy", func(ctx context.Context) error {
			_, err := d.CreatePolicy(ctx, pgmo.CreatePolicyRequest{Schema: "s", Table: "t", Name: "p", Using: "a > 0" + c, WithCheck: "a > 1" + c})
			return err
		}, []string{") WITH CHECK (a > 1", ")"}},
		{"alter policy", func(ctx context.Context) error {
			return policy.Alter(ctx, pgmo.PolicyChanges{Using: new("a > 0" + c), WithCheck: new("a > 1" + c)})
		}, []string{") WITH CHECK (a > 1", ")"}},
		{"trigger", func(ctx context.Context) error {
			_, err := d.CreateTrigger(ctx, pgmo.CreateTriggerRequest{Schema: "s", Table: "t", Name: "tg", Timing: pgmo.TriggerBefore, Events: []pgmo.TriggerEvent{pgmo.TriggerInsert},
				ForEachRow: true, When: "NEW.a > 0" + c, Function: pgmo.ObjectName{Schema: "s", Name: "f"}})
			return err
		}, []string{") EXECUTE FUNCTION s.f()"}},
		{"function", func(ctx context.Context) error {
			_, err := d.CreateFunction(ctx, pgmo.CreateFunctionRequest{Schema: "s", Name: "f", Language: "sql", Body: "SELECT 1", Returns: "integer" + c, Strict: true,
				Arguments: []pgmo.RoutineArgumentSpec{{Name: "a", Type: "integer" + c, Default: "0" + c}}})
			return err
		}, []string{" DEFAULT 0", ") RETURNS integer", " LANGUAGE sql STRICT AS $$SELECT 1$$"}},
		{"sequence", func(ctx context.Context) error {
			_, err := d.CreateSequence(ctx, pgmo.CreateSequenceRequest{Schema: "s", Name: "q", SequenceOptions: pgmo.SequenceOptions{DataType: "integer" + c, Cycle: new(true)}})
			return err
		}, []string{" CYCLE"}},
	}
	for _, tc := range cases {
		ctx, script := pgmo.WithScript(t.Context())
		if err := tc.write(ctx); err != nil || script.Len() != 1 {
			t.Errorf("%s: error %v, %d statements", tc.name, err, script.Len())
			continue
		}
		parts := strings.Split(script.Entries()[0].SQL, c+"\n")
		if len(parts) != len(tc.wants)+1 || strings.Contains(strings.Join(parts, ""), "--") {
			t.Errorf("%s: %q: a comment swallows what follows", tc.name, script.Entries()[0].SQL)
			continue
		}
		for i, want := range tc.wants {
			if parts[i+1] != want {
				t.Errorf("%s: after comment %d: %q, want %q", tc.name, i+1, parts[i+1], want)
			}
		}
	}
	// Anything but a trailing -- comment is written as given.
	for _, q := range []string{"SELECT '-- no'", "SELECT 1 /* -- */", "SELECT 1 -- x\nAS a", "SELECT $$ -- $$"} {
		ctx, script := pgmo.WithScript(t.Context())
		_, err := d.CreateView(ctx, pgmo.CreateViewRequest{Schema: "s", Name: "v", Query: q})
		if err != nil || script.Len() != 1 || script.Entries()[0].SQL != "CREATE VIEW s.v AS "+q {
			t.Errorf("%q: error %v, script %q", q, err, script)
		}
	}
}
