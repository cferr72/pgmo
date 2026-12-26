-- PostgreSQL 15
SELECT c.oid, n.nspname::pg_catalog.text, c.relname::pg_catalog.text, c.relkind::pg_catalog.text, c.relispartition,
	k.oid IS NOT NULL, c.reltuples::double precision, c.relpages::bigint, 0::bigint,
	pg_catalog.current_setting('block_size')::bigint,
	COALESCE(s.n_dead_tup, 0), COALESCE(s.n_mod_since_analyze, 0), COALESCE(s.n_ins_since_vacuum, 0),
	GREATEST(s.last_vacuum, s.last_autovacuum), GREATEST(s.last_analyze, s.last_autoanalyze),
	CASE WHEN c.relkind = 'p' THEN 0 ELSE GREATEST(pg_catalog.age(c.relfrozenxid), pg_catalog.age(tc.relfrozenxid)) END::bigint,
	CASE WHEN c.relkind = 'p' THEN 0 ELSE GREATEST(pg_catalog.mxid_age(c.relminmxid), pg_catalog.mxid_age(tc.relminmxid)) END::bigint,
	COALESCE(c.reloptions, '{}'),
	COALESCE((SELECT o.option_value::boolean FROM pg_catalog.pg_options_to_table(c.reloptions) AS o
		WHERE o.option_name = 'autovacuum_enabled'), true),
	(SELECT pg_catalog.array_agg(COALESCE(pg_catalog.current_setting(g.name, true), '') ORDER BY g.ord)
		FROM pg_catalog.unnest($1::pg_catalog.text[]) WITH ORDINALITY AS g (name, ord))
FROM pg_catalog.pg_class c
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
LEFT JOIN pg_catalog.pg_class tc ON tc.oid = c.reltoastrelid
LEFT JOIN pg_catalog.pg_constraint k ON k.conrelid = c.oid AND k.contype = 'p'
LEFT JOIN pg_catalog.pg_stat_all_tables s ON s.relid = c.oid
WHERE c.relkind IN ('r', 'p', 'm') AND c.relpersistence <> 't'
-- PostgreSQL 16
SELECT c.oid, n.nspname::pg_catalog.text, c.relname::pg_catalog.text, c.relkind::pg_catalog.text, c.relispartition,
	k.oid IS NOT NULL, c.reltuples::double precision, c.relpages::bigint, 0::bigint,
	pg_catalog.current_setting('block_size')::bigint,
	COALESCE(s.n_dead_tup, 0), COALESCE(s.n_mod_since_analyze, 0), COALESCE(s.n_ins_since_vacuum, 0),
	GREATEST(s.last_vacuum, s.last_autovacuum), GREATEST(s.last_analyze, s.last_autoanalyze),
	CASE WHEN c.relkind = 'p' THEN 0 ELSE GREATEST(pg_catalog.age(c.relfrozenxid), pg_catalog.age(tc.relfrozenxid)) END::bigint,
	CASE WHEN c.relkind = 'p' THEN 0 ELSE GREATEST(pg_catalog.mxid_age(c.relminmxid), pg_catalog.mxid_age(tc.relminmxid)) END::bigint,
	COALESCE(c.reloptions, '{}'),
	COALESCE((SELECT o.option_value::boolean FROM pg_catalog.pg_options_to_table(c.reloptions) AS o
		WHERE o.option_name = 'autovacuum_enabled'), true),
	(SELECT pg_catalog.array_agg(COALESCE(pg_catalog.current_setting(g.name, true), '') ORDER BY g.ord)
		FROM pg_catalog.unnest($1::pg_catalog.text[]) WITH ORDINALITY AS g (name, ord))
FROM pg_catalog.pg_class c
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
LEFT JOIN pg_catalog.pg_class tc ON tc.oid = c.reltoastrelid
LEFT JOIN pg_catalog.pg_constraint k ON k.conrelid = c.oid AND k.contype = 'p'
LEFT JOIN pg_catalog.pg_stat_all_tables s ON s.relid = c.oid
WHERE c.relkind IN ('r', 'p', 'm') AND c.relpersistence <> 't'
-- PostgreSQL 17
SELECT c.oid, n.nspname::pg_catalog.text, c.relname::pg_catalog.text, c.relkind::pg_catalog.text, c.relispartition,
	k.oid IS NOT NULL, c.reltuples::double precision, c.relpages::bigint, 0::bigint,
	pg_catalog.current_setting('block_size')::bigint,
	COALESCE(s.n_dead_tup, 0), COALESCE(s.n_mod_since_analyze, 0), COALESCE(s.n_ins_since_vacuum, 0),
	GREATEST(s.last_vacuum, s.last_autovacuum), GREATEST(s.last_analyze, s.last_autoanalyze),
	CASE WHEN c.relkind = 'p' THEN 0 ELSE GREATEST(pg_catalog.age(c.relfrozenxid), pg_catalog.age(tc.relfrozenxid)) END::bigint,
	CASE WHEN c.relkind = 'p' THEN 0 ELSE GREATEST(pg_catalog.mxid_age(c.relminmxid), pg_catalog.mxid_age(tc.relminmxid)) END::bigint,
	COALESCE(c.reloptions, '{}'),
	COALESCE((SELECT o.option_value::boolean FROM pg_catalog.pg_options_to_table(c.reloptions) AS o
		WHERE o.option_name = 'autovacuum_enabled'), true),
	(SELECT pg_catalog.array_agg(COALESCE(pg_catalog.current_setting(g.name, true), '') ORDER BY g.ord)
		FROM pg_catalog.unnest($1::pg_catalog.text[]) WITH ORDINALITY AS g (name, ord))
FROM pg_catalog.pg_class c
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
LEFT JOIN pg_catalog.pg_class tc ON tc.oid = c.reltoastrelid
LEFT JOIN pg_catalog.pg_constraint k ON k.conrelid = c.oid AND k.contype = 'p'
LEFT JOIN pg_catalog.pg_stat_all_tables s ON s.relid = c.oid
WHERE c.relkind IN ('r', 'p', 'm') AND c.relpersistence <> 't'
-- PostgreSQL 18
SELECT c.oid, n.nspname::pg_catalog.text, c.relname::pg_catalog.text, c.relkind::pg_catalog.text, c.relispartition,
	k.oid IS NOT NULL, c.reltuples::double precision, c.relpages::bigint, c.relallfrozen::bigint,
	pg_catalog.current_setting('block_size')::bigint,
	COALESCE(s.n_dead_tup, 0), COALESCE(s.n_mod_since_analyze, 0), COALESCE(s.n_ins_since_vacuum, 0),
	GREATEST(s.last_vacuum, s.last_autovacuum), GREATEST(s.last_analyze, s.last_autoanalyze),
	CASE WHEN c.relkind = 'p' THEN 0 ELSE GREATEST(pg_catalog.age(c.relfrozenxid), pg_catalog.age(tc.relfrozenxid)) END::bigint,
	CASE WHEN c.relkind = 'p' THEN 0 ELSE GREATEST(pg_catalog.mxid_age(c.relminmxid), pg_catalog.mxid_age(tc.relminmxid)) END::bigint,
	COALESCE(c.reloptions, '{}'),
	COALESCE((SELECT o.option_value::boolean FROM pg_catalog.pg_options_to_table(c.reloptions) AS o
		WHERE o.option_name = 'autovacuum_enabled'), true),
	(SELECT pg_catalog.array_agg(COALESCE(pg_catalog.current_setting(g.name, true), '') ORDER BY g.ord)
		FROM pg_catalog.unnest($1::pg_catalog.text[]) WITH ORDINALITY AS g (name, ord))
FROM pg_catalog.pg_class c
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
LEFT JOIN pg_catalog.pg_class tc ON tc.oid = c.reltoastrelid
LEFT JOIN pg_catalog.pg_constraint k ON k.conrelid = c.oid AND k.contype = 'p'
LEFT JOIN pg_catalog.pg_stat_all_tables s ON s.relid = c.oid
WHERE c.relkind IN ('r', 'p', 'm') AND c.relpersistence <> 't'
-- PostgreSQL 19
SELECT c.oid, n.nspname::pg_catalog.text, c.relname::pg_catalog.text, c.relkind::pg_catalog.text, c.relispartition,
	k.oid IS NOT NULL, c.reltuples::double precision, c.relpages::bigint, c.relallfrozen::bigint,
	pg_catalog.current_setting('block_size')::bigint,
	COALESCE(s.n_dead_tup, 0), COALESCE(s.n_mod_since_analyze, 0), COALESCE(s.n_ins_since_vacuum, 0),
	GREATEST(s.last_vacuum, s.last_autovacuum), GREATEST(s.last_analyze, s.last_autoanalyze),
	CASE WHEN c.relkind = 'p' THEN 0 ELSE GREATEST(pg_catalog.age(c.relfrozenxid), pg_catalog.age(tc.relfrozenxid)) END::bigint,
	CASE WHEN c.relkind = 'p' THEN 0 ELSE GREATEST(pg_catalog.mxid_age(c.relminmxid), pg_catalog.mxid_age(tc.relminmxid)) END::bigint,
	COALESCE(c.reloptions, '{}'),
	COALESCE((SELECT o.option_value::boolean FROM pg_catalog.pg_options_to_table(c.reloptions) AS o
		WHERE o.option_name = 'autovacuum_enabled'), true),
	(SELECT pg_catalog.array_agg(COALESCE(pg_catalog.current_setting(g.name, true), '') ORDER BY g.ord)
		FROM pg_catalog.unnest($1::pg_catalog.text[]) WITH ORDINALITY AS g (name, ord))
FROM pg_catalog.pg_class c
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
LEFT JOIN pg_catalog.pg_class tc ON tc.oid = c.reltoastrelid
LEFT JOIN pg_catalog.pg_constraint k ON k.conrelid = c.oid AND k.contype = 'p'
LEFT JOIN pg_catalog.pg_stat_all_tables s ON s.relid = c.oid
WHERE c.relkind IN ('r', 'p', 'm') AND c.relpersistence <> 't'
