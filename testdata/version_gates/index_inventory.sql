-- PostgreSQL 15
SELECT c.oid, n.nspname::pg_catalog.text, c.relname::pg_catalog.text, t.oid, t.relname::pg_catalog.text, t.relkind::pg_catalog.text,
	c.relkind = 'I', COALESCE(r.oid, 0::pg_catalog.oid), COALESCE(r.relname::pg_catalog.text, ''), am.amname::pg_catalog.text,
	i.indisunique, i.indisprimary, i.indisexclusion, i.indisreplident, i.indisclustered,
	i.indimmediate, i.indnullsnotdistinct, i.indisvalid AND i.indisready AND i.indislive,
	COALESCE(k.conname::pg_catalog.text, ''),
	pg_catalog.concat_ws(' ', i.indrelid::pg_catalog.text, c.relam::pg_catalog.text, i.indnkeyatts::pg_catalog.text,
		'[' || i.indkey::pg_catalog.text || ']', '[' || i.indclass::pg_catalog.text || ']',
		'[' || i.indcollation::pg_catalog.text || ']', '[' || i.indoption::pg_catalog.text || ']',
		pg_catalog.pg_get_expr(i.indexprs, i.indrelid), 'WHERE ' || pg_catalog.pg_get_expr(i.indpred, i.indrelid)),
	c.relpages::bigint * pg_catalog.current_setting('block_size')::bigint,
	COALESCE(s.idx_scan, 0), NULL::pg_catalog.timestamptz
FROM pg_catalog.pg_index i
JOIN pg_catalog.pg_class c ON c.oid = i.indexrelid
JOIN pg_catalog.pg_class t ON t.oid = i.indrelid
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
JOIN pg_catalog.pg_am am ON am.oid = c.relam
LEFT JOIN pg_catalog.pg_constraint k ON k.conindid = c.oid AND k.conrelid = i.indrelid AND k.contype IN ('p', 'u', 'x')
LEFT JOIN pg_catalog.pg_class r ON r.oid = pg_catalog.pg_partition_root(c.oid) AND r.oid <> c.oid
LEFT JOIN pg_catalog.pg_stat_all_indexes s ON s.indexrelid = c.oid
WHERE t.relkind IN ('r', 'p', 'm') AND c.relpersistence <> 't'
-- PostgreSQL 16
SELECT c.oid, n.nspname::pg_catalog.text, c.relname::pg_catalog.text, t.oid, t.relname::pg_catalog.text, t.relkind::pg_catalog.text,
	c.relkind = 'I', COALESCE(r.oid, 0::pg_catalog.oid), COALESCE(r.relname::pg_catalog.text, ''), am.amname::pg_catalog.text,
	i.indisunique, i.indisprimary, i.indisexclusion, i.indisreplident, i.indisclustered,
	i.indimmediate, i.indnullsnotdistinct, i.indisvalid AND i.indisready AND i.indislive,
	COALESCE(k.conname::pg_catalog.text, ''),
	pg_catalog.concat_ws(' ', i.indrelid::pg_catalog.text, c.relam::pg_catalog.text, i.indnkeyatts::pg_catalog.text,
		'[' || i.indkey::pg_catalog.text || ']', '[' || i.indclass::pg_catalog.text || ']',
		'[' || i.indcollation::pg_catalog.text || ']', '[' || i.indoption::pg_catalog.text || ']',
		pg_catalog.pg_get_expr(i.indexprs, i.indrelid), 'WHERE ' || pg_catalog.pg_get_expr(i.indpred, i.indrelid)),
	c.relpages::bigint * pg_catalog.current_setting('block_size')::bigint,
	COALESCE(s.idx_scan, 0), s.last_idx_scan
FROM pg_catalog.pg_index i
JOIN pg_catalog.pg_class c ON c.oid = i.indexrelid
JOIN pg_catalog.pg_class t ON t.oid = i.indrelid
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
JOIN pg_catalog.pg_am am ON am.oid = c.relam
LEFT JOIN pg_catalog.pg_constraint k ON k.conindid = c.oid AND k.conrelid = i.indrelid AND k.contype IN ('p', 'u', 'x')
LEFT JOIN pg_catalog.pg_class r ON r.oid = pg_catalog.pg_partition_root(c.oid) AND r.oid <> c.oid
LEFT JOIN pg_catalog.pg_stat_all_indexes s ON s.indexrelid = c.oid
WHERE t.relkind IN ('r', 'p', 'm') AND c.relpersistence <> 't'
-- PostgreSQL 17
SELECT c.oid, n.nspname::pg_catalog.text, c.relname::pg_catalog.text, t.oid, t.relname::pg_catalog.text, t.relkind::pg_catalog.text,
	c.relkind = 'I', COALESCE(r.oid, 0::pg_catalog.oid), COALESCE(r.relname::pg_catalog.text, ''), am.amname::pg_catalog.text,
	i.indisunique, i.indisprimary, i.indisexclusion, i.indisreplident, i.indisclustered,
	i.indimmediate, i.indnullsnotdistinct, i.indisvalid AND i.indisready AND i.indislive,
	COALESCE(k.conname::pg_catalog.text, ''),
	pg_catalog.concat_ws(' ', i.indrelid::pg_catalog.text, c.relam::pg_catalog.text, i.indnkeyatts::pg_catalog.text,
		'[' || i.indkey::pg_catalog.text || ']', '[' || i.indclass::pg_catalog.text || ']',
		'[' || i.indcollation::pg_catalog.text || ']', '[' || i.indoption::pg_catalog.text || ']',
		pg_catalog.pg_get_expr(i.indexprs, i.indrelid), 'WHERE ' || pg_catalog.pg_get_expr(i.indpred, i.indrelid)),
	c.relpages::bigint * pg_catalog.current_setting('block_size')::bigint,
	COALESCE(s.idx_scan, 0), s.last_idx_scan
FROM pg_catalog.pg_index i
JOIN pg_catalog.pg_class c ON c.oid = i.indexrelid
JOIN pg_catalog.pg_class t ON t.oid = i.indrelid
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
JOIN pg_catalog.pg_am am ON am.oid = c.relam
LEFT JOIN pg_catalog.pg_constraint k ON k.conindid = c.oid AND k.conrelid = i.indrelid AND k.contype IN ('p', 'u', 'x')
LEFT JOIN pg_catalog.pg_class r ON r.oid = pg_catalog.pg_partition_root(c.oid) AND r.oid <> c.oid
LEFT JOIN pg_catalog.pg_stat_all_indexes s ON s.indexrelid = c.oid
WHERE t.relkind IN ('r', 'p', 'm') AND c.relpersistence <> 't'
-- PostgreSQL 18
SELECT c.oid, n.nspname::pg_catalog.text, c.relname::pg_catalog.text, t.oid, t.relname::pg_catalog.text, t.relkind::pg_catalog.text,
	c.relkind = 'I', COALESCE(r.oid, 0::pg_catalog.oid), COALESCE(r.relname::pg_catalog.text, ''), am.amname::pg_catalog.text,
	i.indisunique, i.indisprimary, i.indisexclusion, i.indisreplident, i.indisclustered,
	i.indimmediate, i.indnullsnotdistinct, i.indisvalid AND i.indisready AND i.indislive,
	COALESCE(k.conname::pg_catalog.text, ''),
	pg_catalog.concat_ws(' ', i.indrelid::pg_catalog.text, c.relam::pg_catalog.text, i.indnkeyatts::pg_catalog.text,
		'[' || i.indkey::pg_catalog.text || ']', '[' || i.indclass::pg_catalog.text || ']',
		'[' || i.indcollation::pg_catalog.text || ']', '[' || i.indoption::pg_catalog.text || ']',
		pg_catalog.pg_get_expr(i.indexprs, i.indrelid), 'WHERE ' || pg_catalog.pg_get_expr(i.indpred, i.indrelid)),
	c.relpages::bigint * pg_catalog.current_setting('block_size')::bigint,
	COALESCE(s.idx_scan, 0), s.last_idx_scan
FROM pg_catalog.pg_index i
JOIN pg_catalog.pg_class c ON c.oid = i.indexrelid
JOIN pg_catalog.pg_class t ON t.oid = i.indrelid
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
JOIN pg_catalog.pg_am am ON am.oid = c.relam
LEFT JOIN pg_catalog.pg_constraint k ON k.conindid = c.oid AND k.conrelid = i.indrelid AND k.contype IN ('p', 'u', 'x')
LEFT JOIN pg_catalog.pg_class r ON r.oid = pg_catalog.pg_partition_root(c.oid) AND r.oid <> c.oid
LEFT JOIN pg_catalog.pg_stat_all_indexes s ON s.indexrelid = c.oid
WHERE t.relkind IN ('r', 'p', 'm') AND c.relpersistence <> 't'
-- PostgreSQL 19
SELECT c.oid, n.nspname::pg_catalog.text, c.relname::pg_catalog.text, t.oid, t.relname::pg_catalog.text, t.relkind::pg_catalog.text,
	c.relkind = 'I', COALESCE(r.oid, 0::pg_catalog.oid), COALESCE(r.relname::pg_catalog.text, ''), am.amname::pg_catalog.text,
	i.indisunique, i.indisprimary, i.indisexclusion, i.indisreplident, i.indisclustered,
	i.indimmediate, i.indnullsnotdistinct, i.indisvalid AND i.indisready AND i.indislive,
	COALESCE(k.conname::pg_catalog.text, ''),
	pg_catalog.concat_ws(' ', i.indrelid::pg_catalog.text, c.relam::pg_catalog.text, i.indnkeyatts::pg_catalog.text,
		'[' || i.indkey::pg_catalog.text || ']', '[' || i.indclass::pg_catalog.text || ']',
		'[' || i.indcollation::pg_catalog.text || ']', '[' || i.indoption::pg_catalog.text || ']',
		pg_catalog.pg_get_expr(i.indexprs, i.indrelid), 'WHERE ' || pg_catalog.pg_get_expr(i.indpred, i.indrelid)),
	c.relpages::bigint * pg_catalog.current_setting('block_size')::bigint,
	COALESCE(s.idx_scan, 0), s.last_idx_scan
FROM pg_catalog.pg_index i
JOIN pg_catalog.pg_class c ON c.oid = i.indexrelid
JOIN pg_catalog.pg_class t ON t.oid = i.indrelid
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
JOIN pg_catalog.pg_am am ON am.oid = c.relam
LEFT JOIN pg_catalog.pg_constraint k ON k.conindid = c.oid AND k.conrelid = i.indrelid AND k.contype IN ('p', 'u', 'x')
LEFT JOIN pg_catalog.pg_class r ON r.oid = pg_catalog.pg_partition_root(c.oid) AND r.oid <> c.oid
LEFT JOIN pg_catalog.pg_stat_all_indexes s ON s.indexrelid = c.oid
WHERE t.relkind IN ('r', 'p', 'm') AND c.relpersistence <> 't'
