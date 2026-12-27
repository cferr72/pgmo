package pgmo

import (
	"container/heap"
	"context"
	"fmt"
	"slices"

	"github.com/radix29/pgmo/pgsql"
)

// ============================================================
// Dependency order for a whole-database script (P5.3)
// ============================================================
//
// The order comes from pg_depend's raw edges, as pg_dump's does, not from
// Database.Dependencies' folded ones: every edge between two objects
// created after initdb (OID >= 16384; the pinned and initdb objects are in
// every database) is read once, and each end is mapped to the script item
// creating it:
//
//   - an object with an internal ('i'), partition ('P') or extension ('e')
//     edge is part of what that edge points to — an array type of its
//     element type, a rowtype of its relation, a constraint's index of the
//     constraint, a foreign key's triggers of the key, a partition's index
//     of its parent's, a member of its extension — and is never an item of
//     its own;
//   - a column default, a constraint, an index, a trigger, a rule, a policy
//     or a statistics object no item creates is its relation's (or its
//     domain's) part: a table's CHECK constraints and defaults are written
//     in its CREATE TABLE, a materialized view's indexes in its script;
//   - an operator or function of an operator class or family is that class's
//     or family's part, as operator_class.go tells them apart;
//   - a publication's table or schema entry is the publication's part, so the
//     publication follows what it names;
//   - an edge to anything else after initdb, of a kind pgmo does not script,
//     makes the item
//     needing it a note (scriptQueue), and everything needing that item in
//     turn.
//
// The items are then sorted (Kahn's algorithm, ties by rank, schema and
// name). A loop — which PostgreSQL lets exist, since CREATE OR REPLACE and
// ALTER can close one — is repaired as pg_dump repairs it: a base type and
// its I/O functions through a shell type created first (always: they form
// one by construction); a table and a function its default or CHECK
// constraint calls, which reads the table, by detaching that default or
// constraint into an ALTER TABLE after the function; a domain and a function
// its CHECK constraint calls, which takes the domain, by detaching the
// constraint into an ALTER DOMAIN; a view and a SQL-body function reading
// each other by creating the view first as a dummy — its columns, all NULL —
// and replacing it after the function; an operator family and a loose member
// needing one of its classes, by adding the members after; and any other loop is broken at its
// first item, with a Warning saying the replay may fail there.

// FirstNormalObjectID is the first OID PostgreSQL gives an object created
// after initdb (FirstNormalObjectId): every object below it is in every new
// database already.
const FirstNormalObjectID OID = 16384

// orderEdgeRow is one pg_depend edge: obj depends on ref with deptype.
type orderEdgeRow struct {
	obj, ref ObjectAddress
	deptype  string
}

// orderEdgesQuery reads every pg_depend edge between objects created after
// initdb. The pin rows ('p') have objid 0 and are left out by the bound.
const orderEdgesQuery = `SELECT oc.relname::pg_catalog.text, d.objid, d.deptype::pg_catalog.text,
	rc.relname::pg_catalog.text, d.refobjid
FROM pg_catalog.pg_depend d
JOIN pg_catalog.pg_class oc ON oc.oid = d.classid
JOIN pg_catalog.pg_class rc ON rc.oid = d.refclassid
WHERE d.objid >= 16384 AND d.refobjid >= 16384
ORDER BY 1, 2, 4, 5, 3`

// orderPartRow is a part of a relation or domain: a column default, a
// constraint, an index, a trigger, a rule, a policy or a statistics object,
// with the object it belongs to. name and kind are what detaching it needs:
// a default's column, and whether it is a generated column's expression
// (kind "g"), which cannot be added later; a constraint's name and contype.
// An index has its name (linkCopyNames).
type orderPartRow struct {
	part, owner ObjectAddress
	name, kind  string
}

// orderPartsQuery reads, for every part created after initdb, the relation
// or domain it belongs to.
const orderPartsQuery = `SELECT 'pg_attrdef'::pg_catalog.text, ad.oid, 'pg_class'::pg_catalog.text, ad.adrelid,
	a.attname::pg_catalog.text, CASE WHEN a.attgenerated <> '' THEN 'g' ELSE 'd' END
FROM pg_catalog.pg_attrdef ad
JOIN pg_catalog.pg_attribute a ON a.attrelid = ad.adrelid AND a.attnum = ad.adnum
WHERE ad.oid >= 16384
UNION ALL
SELECT 'pg_constraint', c.oid, CASE WHEN c.conrelid <> 0 THEN 'pg_class' ELSE 'pg_type' END,
	CASE WHEN c.conrelid <> 0 THEN c.conrelid ELSE c.contypid END, c.conname::pg_catalog.text, c.contype::pg_catalog.text
FROM pg_catalog.pg_constraint c
WHERE c.oid >= 16384 AND (c.conrelid <> 0 OR c.contypid <> 0)
UNION ALL
SELECT 'pg_class', i.indexrelid, 'pg_class', i.indrelid, c.relname::pg_catalog.text, ''
FROM pg_catalog.pg_index i
JOIN pg_catalog.pg_class c ON c.oid = i.indexrelid
WHERE i.indexrelid >= 16384
UNION ALL
SELECT 'pg_trigger', t.oid, 'pg_class', t.tgrelid, '', '' FROM pg_catalog.pg_trigger t WHERE t.oid >= 16384
UNION ALL
SELECT 'pg_rewrite', r.oid, 'pg_class', r.ev_class, '', '' FROM pg_catalog.pg_rewrite r WHERE r.oid >= 16384
UNION ALL
SELECT 'pg_policy', p.oid, 'pg_class', p.polrelid, '', '' FROM pg_catalog.pg_policy p WHERE p.oid >= 16384
UNION ALL
SELECT 'pg_statistic_ext', s.oid, 'pg_class', s.stxrelid, '', '' FROM pg_catalog.pg_statistic_ext s WHERE s.oid >= 16384
UNION ALL
SELECT 'pg_publication_rel', pr.oid, 'pg_publication', pr.prpubid, '', '' FROM pg_catalog.pg_publication_rel pr
UNION ALL
SELECT 'pg_publication_namespace', pn.oid, 'pg_publication', pn.pnpubid, '', '' FROM pg_catalog.pg_publication_namespace pn
ORDER BY 1, 2`

// readOrderGraph reads the database's edges and parts, on the render
// transaction ctx carries.
func (d *Database) readOrderGraph(ctx context.Context) ([]orderEdgeRow, []orderPartRow, error) {
	q, err := d.server.onDatabase(ctx, d.Name)
	if err != nil {
		return nil, nil, err
	}
	edges, err := scanRows(ctx, q, fmt.Sprintf("read the dependency order of database %q", d.Name),
		func(scan func(...any) error) (orderEdgeRow, error) {
			var e orderEdgeRow
			err := scan(&e.obj.Catalog, &e.obj.OID, &e.deptype, &e.ref.Catalog, &e.ref.OID)
			return e, err
		}, orderEdgesQuery)
	if err != nil {
		return nil, nil, err
	}
	parts, err := scanRows(ctx, q, fmt.Sprintf("read the object parts of database %q", d.Name),
		func(scan func(...any) error) (orderPartRow, error) {
			var p orderPartRow
			err := scan(&p.part.Catalog, &p.part.OID, &p.owner.Catalog, &p.owner.OID, &p.name, &p.kind)
			return p, err
		}, orderPartsQuery)
	if err != nil {
		return nil, nil, err
	}
	return edges, parts, nil
}

// extensionDependency is one ALTER … DEPENDS ON EXTENSION: obj is dropped with
// the extension, though not its member.
type extensionDependency struct {
	obj, extension ObjectAddress
	name           string // the object's own name, "" for one with none
	statement      string
}

// extensionDependenciesQuery reads the 'x' edges of pg_depend, each with the
// type and identity pg_identify_object gives its object: the latter names a
// function, a materialized view, an index and a trigger ("t on s.r") as ALTER
// does. It ends in its WHERE, without the ORDER BY.
const extensionDependenciesQuery = `SELECT oc.relname::pg_catalog.text, d.objid, d.refobjid, COALESCE(i.name, ''),
	i.type, i.identity, e.extname::pg_catalog.text
FROM pg_catalog.pg_depend d
JOIN pg_catalog.pg_class oc ON oc.oid = d.classid
JOIN pg_catalog.pg_extension e ON e.oid = d.refobjid
CROSS JOIN LATERAL pg_catalog.pg_identify_object(d.classid, d.objid, 0) AS i
WHERE d.deptype = 'x' AND d.refclassid = 'pg_catalog.pg_extension'::pg_catalog.regclass AND d.objid >= 16384`

const extensionDependenciesOrder = `
ORDER BY 1, i.identity COLLATE pg_catalog."C"`

// extensionDependenciesOfObject narrows extensionDependenciesQuery to the object $2 of
// the catalog $1 and, of a relation, its indexes and triggers. Not an index
// attached to a parent's: the name it is made again under is the server's.
const extensionDependenciesOfObject = `
	AND (oc.relname = $1::pg_catalog.text AND d.objid = $2::pg_catalog.oid
		OR $1::pg_catalog.text = 'pg_class' AND (
			oc.relname = 'pg_class' AND d.objid IN (SELECT x.indexrelid FROM pg_catalog.pg_index x
				JOIN pg_catalog.pg_class xc ON xc.oid = x.indexrelid
				WHERE x.indrelid = $2::pg_catalog.oid AND NOT xc.relispartition)
			OR oc.relname = 'pg_trigger' AND d.objid IN (SELECT t.oid FROM pg_catalog.pg_trigger t WHERE t.tgrelid = $2::pg_catalog.oid)))`

// extensionDependents are the keywords ALTER takes for the types of object
// that may depend on an extension, by pg_identify_object's name.
var extensionDependents = map[string]string{
	"function":          "FUNCTION",
	"procedure":         "PROCEDURE",
	"materialized view": "MATERIALIZED VIEW",
	"index":             "INDEX",
	"trigger":           "TRIGGER",
}

// extensionDependencies reads extensionDependenciesQuery, on the render
// transaction ctx carries.
func (d *Database) extensionDependencies(ctx context.Context) ([]extensionDependency, error) {
	return d.readExtensionDependencies(ctx, "")
}

// extensionDependenciesOf is extensionDependencies of the object at addr and,
// of a relation, its indexes and triggers.
func (d *Database) extensionDependenciesOf(ctx context.Context, addr ObjectAddress) ([]extensionDependency, error) {
	return d.readExtensionDependencies(ctx, extensionDependenciesOfObject, addr.Catalog, addr.OID)
}

func (d *Database) readExtensionDependencies(ctx context.Context, where string, args ...any) ([]extensionDependency, error) {
	q, err := d.server.onDatabase(ctx, d.Name)
	if err != nil {
		return nil, err
	}
	return scanRows(ctx, q, fmt.Sprintf("read what depends on the extensions of database %q", d.Name),
		func(scan func(...any) error) (extensionDependency, error) {
			x := extensionDependency{extension: ObjectAddress{Catalog: "pg_extension"}}
			var typ, identity, extension string
			if err := scan(&x.obj.Catalog, &x.obj.OID, &x.extension.OID, &x.name, &typ, &identity, &extension); err != nil {
				return x, err
			}
			keyword, ok := extensionDependents[typ]
			if !ok {
				return x, unsupportedf("pgmo: a %s that depends on extension %s", typ, pgsql.QuoteIdent(extension))
			}
			x.statement = "ALTER " + keyword + " " + identity + " DEPENDS ON EXTENSION " + pgsql.QuoteIdent(extension)
			return x, nil
		}, extensionDependenciesQuery+where+extensionDependenciesOrder, args...)
}

// unscriptedObjectsQuery describes the user objects of the kinds pgmo reads
// and scripts none of: the subscriptions of this database.
const unscriptedObjectsQuery = `SELECT o.description
FROM (SELECT pg_catalog.pg_describe_object('pg_catalog.pg_subscription'::pg_catalog.regclass, s.oid, 0) AS description
	FROM pg_catalog.pg_subscription s
	JOIN pg_catalog.pg_database db ON db.oid = s.subdbid
	WHERE db.datname = pg_catalog.current_database()) AS o
WHERE o.description IS NOT NULL
ORDER BY o.description COLLATE pg_catalog."C"`

// unscriptedObjects reads unscriptedObjectsQuery, on the render transaction
// ctx carries.
func (d *Database) unscriptedObjects(ctx context.Context) ([]string, error) {
	q, err := d.server.onDatabase(ctx, d.Name)
	if err != nil {
		return nil, err
	}
	return scanRows(ctx, q, fmt.Sprintf("read what is not scripted of database %q", d.Name),
		func(scan func(...any) error) (string, error) {
			var s string
			err := scan(&s)
			return s, err
		}, unscriptedObjectsQuery)
}

// describeObjectsQuery describes objects by catalog name and OID, in the
// order given: what a note names an object pgmo does not script by.
const describeObjectsQuery = `SELECT pg_catalog.pg_describe_object(c.oid, a.obj, 0)
FROM ROWS FROM (pg_catalog.unnest($1::pg_catalog.text[]), pg_catalog.unnest($2::pg_catalog.oid[])) WITH ORDINALITY AS a(cat, obj, n)
JOIN pg_catalog.pg_class c ON c.relname = a.cat AND c.relnamespace = 'pg_catalog'::pg_catalog.regnamespace
ORDER BY a.n`

// describeObjects is each address's pg_describe_object text, in order.
func (d *Database) describeObjects(ctx context.Context, addrs []ObjectAddress) ([]string, error) {
	if len(addrs) == 0 {
		return nil, nil
	}
	q, err := d.server.onDatabase(ctx, d.Name)
	if err != nil {
		return nil, err
	}
	cats, oids := make([]string, len(addrs)), make([]OID, len(addrs))
	for i, a := range addrs {
		cats[i], oids[i] = a.Catalog, a.OID
	}
	return scanRows(ctx, q, fmt.Sprintf("describe objects in database %q", d.Name),
		func(scan func(...any) error) (string, error) {
			var s *string
			err := scan(&s)
			if s == nil {
				return "", err
			}
			return *s, err
		}, describeObjectsQuery, cats, oids)
}

// ------------------------------------------------------------
// The graph
// ------------------------------------------------------------

// orderPart is a part of an item whose edges the item carries: a column
// default or a constraint written inside CREATE TABLE, a constraint inside
// CREATE DOMAIN, a view's query (viewQueryPart), an operator family's loose
// members (familyMembersPart). A detachable one can be
// written as a statement of its own after the item instead, which breaks a
// loop through it.
type orderPart struct {
	name       string // the column's or the constraint's
	constraint bool
	query      bool
	members    bool
	detachable bool
}

// viewQueryPart is everything of a view but its columns' names and types:
// its query and its column defaults, detached together (viewItem).
var viewQueryPart = orderPart{query: true, detachable: true}

// orderWait is one unmet need of an item: whole when the item itself needs
// the other, parts when (only) these parts of it do.
type orderWait struct {
	whole bool
	parts []orderPart
}

// orderGraph is the items of a database script and what each needs.
type orderGraph struct {
	items []*dbItem
	// needs is, per item, the items it needs created first (by index),
	// each with how; dependents the reverse. queued marks the items sort
	// has made ready.
	needs      []map[int]*orderWait
	dependents [][]int
	queued     []bool
	// follows are the needs, from and to, that are of the order alone (follow).
	follows map[[2]int]bool
}

// addItem appends it to the graph and returns its index.
func (g *orderGraph) addItem(it *dbItem) int {
	g.items = append(g.items, it)
	g.needs = append(g.needs, nil)
	g.dependents = append(g.dependents, nil)
	g.queued = append(g.queued, false)
	return len(g.items) - 1
}

// add records that from needs to, through part when part is set; a self
// edge is dropped.
func (g *orderGraph) add(from, to int, part *orderPart) {
	if from == to {
		return
	}
	if g.needs[from] == nil {
		g.needs[from] = map[int]*orderWait{}
	}
	w := g.needs[from][to]
	if w == nil {
		w = &orderWait{}
		g.needs[from][to] = w
		g.dependents[to] = append(g.dependents[to], from)
	}
	if part == nil {
		w.whole = true
	} else if !slices.Contains(w.parts, *part) {
		w.parts = append(w.parts, *part)
	}
}

// follow makes from come after to, but not go unscripted with it.
func (g *orderGraph) follow(from, to int) {
	if from == to || g.needs[from][to] != nil {
		return
	}
	g.add(from, to, nil)
	if g.follows == nil {
		g.follows = map[[2]int]bool{}
	}
	g.follows[[2]int{from, to}] = true
}

// reaches reports that from needs to, however indirectly, or is it.
func (g *orderGraph) reaches(from, to int) bool {
	seen := map[int]bool{from: true}
	for stack := []int{from}; len(stack) > 0; {
		i := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if i == to {
			return true
		}
		for j := range g.needs[i] {
			if !seen[j] {
				seen[j] = true
				stack = append(stack, j)
			}
		}
	}
	return false
}

// itemHeap orders ready items by rank, schema, name, then key.
type itemHeap struct {
	g   *orderGraph
	idx []int
}

func (h itemHeap) Len() int           { return len(h.idx) }
func (h itemHeap) Less(i, j int) bool { return h.g.items[h.idx[i]].less(h.g.items[h.idx[j]]) }
func (h itemHeap) Swap(i, j int)      { h.idx[i], h.idx[j] = h.idx[j], h.idx[i] }
func (h *itemHeap) Push(x any)        { h.idx = append(h.idx, x.(int)) }
func (h *itemHeap) Pop() any {
	n := h.idx[len(h.idx)-1]
	h.idx = h.idx[:len(h.idx)-1]
	return n
}

// detacher makes the item writing parts of the item t as statements of
// their own, after it; nil when t cannot detach them.
type detacher func(t *dbItem, parts []orderPart) *dbItem

// sort orders the items so each follows what it needs, repairing loops
// (see the file comment); warnings name each loop broken. detach splits an
// item's parts out. The graph's needs are consumed.
func (g *orderGraph) sort(detach detacher) ([]int, []string) {
	h := &itemHeap{g: g}
	push := func(i int) {
		g.queued[i] = true
		heap.Push(h, i)
	}
	for i := range g.items {
		if len(g.needs[i]) == 0 {
			push(i)
		}
	}
	var out []int
	var warnings []string
	for len(out) < len(g.items) {
		// Default privileges and event triggers act on what is created after
		// them: with nothing else ready, the loops left are broken first.
		if h.Len() == 0 || g.items[h.idx[0]].rank >= rankDefaultPrivileges && g.waiting() {
			warnings = append(warnings, g.repair(detach, push)...)
			continue
		}
		i := heap.Pop(h).(int)
		out = append(out, i)
		for _, d := range g.dependents[i] {
			if _, ok := g.needs[d][i]; !ok {
				continue
			}
			delete(g.needs[d], i)
			if len(g.needs[d]) == 0 && !g.queued[d] {
				push(d)
			}
		}
	}
	return out, warnings
}

// waiting reports whether an item of those before the default privileges
// still needs another. None needs one of the later items.
func (g *orderGraph) waiting() bool {
	for i, it := range g.items {
		if !g.queued[i] && it.rank < rankDefaultPrivileges {
			return true
		}
	}
	return false
}

// lowestNeed is the lowest-ordered item i still needs.
func (g *orderGraph) lowestNeed(i int) int {
	best := -1
	for j := range g.needs[i] {
		if best < 0 || g.items[j].less(g.items[best]) {
			best = j
		}
	}
	return best
}

// repair breaks one loop among the items not yet queued: it walks from the
// lowest of them along each one's lowest need until an item repeats, which
// closes a loop (every one of them still needs something). An item in it
// needing the next only through detachable parts has those parts detached;
// otherwise the loop's lowest item stops waiting for the next.
func (g *orderGraph) repair(detach detacher, push func(int)) []string {
	start := -1
	for i := range g.items {
		if !g.queued[i] && (start < 0 || g.items[i].less(g.items[start])) {
			start = i
		}
	}
	seen := map[int]int{}
	var path []int
	cur := start
	for {
		if pos, ok := seen[cur]; ok {
			path = path[pos:]
			break
		}
		seen[cur] = len(path)
		path = append(path, cur)
		cur = g.lowestNeed(cur)
	}
	next := func(k int) int { return path[(k+1)%len(path)] }

	// An item whose need of the next is only detachable parts.
	pick := -1
	for k, i := range path {
		w := g.needs[i][next(k)]
		if w.whole || len(w.parts) == 0 || slices.ContainsFunc(w.parts, func(p orderPart) bool { return !p.detachable }) {
			continue
		}
		if pick < 0 || g.items[i].less(g.items[path[pick]]) {
			pick = k
		}
	}
	if pick >= 0 {
		t := path[pick]
		parts := slices.Clone(g.needs[t][next(pick)].parts)
		if it := detach(g.items[t], parts); it != nil {
			n := g.addItem(it)
			// Every need of t through those parts is the new item's.
			for to, w := range g.needs[t] {
				var kept []orderPart
				for _, p := range w.parts {
					if slices.Contains(parts, p) {
						g.add(n, to, nil)
					} else {
						kept = append(kept, p)
					}
				}
				w.parts = kept
				if !w.whole && len(w.parts) == 0 {
					delete(g.needs[t], to)
				}
			}
			g.add(n, t, nil)
			if g.items[t].awaited {
				g.awaitDetached(t, n)
			}
			for _, d := range g.dependents[t] {
				if g.items[d].awaits && g.needs[d][t] != nil {
					g.add(d, n, nil)
				}
			}
			if len(g.needs[t]) == 0 {
				push(t)
			}
			return nil
		}
	}

	// Otherwise the loop's lowest item goes first.
	low := 0
	for k := range path {
		if g.items[path[k]].less(g.items[path[low]]) {
			low = k
		}
	}
	i, j := path[low], next(low)
	delete(g.needs[i], j)
	if len(g.needs[i]) == 0 {
		push(i)
	}
	return []string{warningf("dependency loop broken: %s needs %s, which the script creates after it; the replay may fail there",
		g.items[i].obj.Label, g.items[j].obj.Label)}
}

// awaitDetached makes every item needing t need n, the item of t's detached
// parts, as well — but those n itself needs, however indirectly, which are
// why the parts were detached. It closes no new loop.
func (g *orderGraph) awaitDetached(t, n int) {
	needed := map[int]bool{n: true}
	for stack := []int{n}; len(stack) > 0; {
		i := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for j := range g.needs[i] {
			if !needed[j] {
				needed[j] = true
				stack = append(stack, j)
			}
		}
	}
	for _, d := range g.dependents[t] {
		w := g.needs[d][t]
		if w == nil || needed[d] {
			continue
		}
		if w.whole {
			g.add(d, n, nil)
		}
		for _, p := range w.parts {
			g.add(d, n, &p)
		}
	}
}

// warningf formats one DatabaseObjectScript warning, comment-safe: the
// names in it are user data, and String writes it into a -- comment.
func warningf(format string, args ...any) string {
	return pgsql.CommentSafe(fmt.Sprintf(format, args...))
}
