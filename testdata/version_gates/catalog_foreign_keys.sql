-- PostgreSQL 15
SELECT co.conname::pg_catalog.text,
	n.nspname::pg_catalog.text, c.relname::pg_catalog.text,
	fn.nspname::pg_catalog.text, fc.relname::pg_catalog.text,
	ARRAY(SELECT a.attname::pg_catalog.text FROM pg_catalog.unnest(co.conkey) WITH ORDINALITY AS k(num, n)
		JOIN pg_catalog.pg_attribute a ON a.attrelid = co.conrelid AND a.attnum = k.num ORDER BY k.n),
	ARRAY(SELECT a.attname::pg_catalog.text FROM pg_catalog.unnest(co.confkey) WITH ORDINALITY AS k(num, n)
		JOIN pg_catalog.pg_attribute a ON a.attrelid = co.confrelid AND a.attnum = k.num ORDER BY k.n),
	false
FROM pg_catalog.pg_constraint co
JOIN pg_catalog.pg_class c ON c.oid = co.conrelid
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
JOIN pg_catalog.pg_class fc ON fc.oid = co.confrelid
JOIN pg_catalog.pg_namespace fn ON fn.oid = fc.relnamespace
WHERE co.contype = 'f' AND co.conparentid = 0 AND n.nspname !~ '^pg_(toast|temp_|toast_temp_)'
ORDER BY 2, 3, 1
-- PostgreSQL 16
SELECT co.conname::pg_catalog.text,
	n.nspname::pg_catalog.text, c.relname::pg_catalog.text,
	fn.nspname::pg_catalog.text, fc.relname::pg_catalog.text,
	ARRAY(SELECT a.attname::pg_catalog.text FROM pg_catalog.unnest(co.conkey) WITH ORDINALITY AS k(num, n)
		JOIN pg_catalog.pg_attribute a ON a.attrelid = co.conrelid AND a.attnum = k.num ORDER BY k.n),
	ARRAY(SELECT a.attname::pg_catalog.text FROM pg_catalog.unnest(co.confkey) WITH ORDINALITY AS k(num, n)
		JOIN pg_catalog.pg_attribute a ON a.attrelid = co.confrelid AND a.attnum = k.num ORDER BY k.n),
	false
FROM pg_catalog.pg_constraint co
JOIN pg_catalog.pg_class c ON c.oid = co.conrelid
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
JOIN pg_catalog.pg_class fc ON fc.oid = co.confrelid
JOIN pg_catalog.pg_namespace fn ON fn.oid = fc.relnamespace
WHERE co.contype = 'f' AND co.conparentid = 0 AND n.nspname !~ '^pg_(toast|temp_|toast_temp_)'
ORDER BY 2, 3, 1
-- PostgreSQL 17
SELECT co.conname::pg_catalog.text,
	n.nspname::pg_catalog.text, c.relname::pg_catalog.text,
	fn.nspname::pg_catalog.text, fc.relname::pg_catalog.text,
	ARRAY(SELECT a.attname::pg_catalog.text FROM pg_catalog.unnest(co.conkey) WITH ORDINALITY AS k(num, n)
		JOIN pg_catalog.pg_attribute a ON a.attrelid = co.conrelid AND a.attnum = k.num ORDER BY k.n),
	ARRAY(SELECT a.attname::pg_catalog.text FROM pg_catalog.unnest(co.confkey) WITH ORDINALITY AS k(num, n)
		JOIN pg_catalog.pg_attribute a ON a.attrelid = co.confrelid AND a.attnum = k.num ORDER BY k.n),
	false
FROM pg_catalog.pg_constraint co
JOIN pg_catalog.pg_class c ON c.oid = co.conrelid
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
JOIN pg_catalog.pg_class fc ON fc.oid = co.confrelid
JOIN pg_catalog.pg_namespace fn ON fn.oid = fc.relnamespace
WHERE co.contype = 'f' AND co.conparentid = 0 AND n.nspname !~ '^pg_(toast|temp_|toast_temp_)'
ORDER BY 2, 3, 1
-- PostgreSQL 18
SELECT co.conname::pg_catalog.text,
	n.nspname::pg_catalog.text, c.relname::pg_catalog.text,
	fn.nspname::pg_catalog.text, fc.relname::pg_catalog.text,
	ARRAY(SELECT a.attname::pg_catalog.text FROM pg_catalog.unnest(co.conkey) WITH ORDINALITY AS k(num, n)
		JOIN pg_catalog.pg_attribute a ON a.attrelid = co.conrelid AND a.attnum = k.num ORDER BY k.n),
	ARRAY(SELECT a.attname::pg_catalog.text FROM pg_catalog.unnest(co.confkey) WITH ORDINALITY AS k(num, n)
		JOIN pg_catalog.pg_attribute a ON a.attrelid = co.confrelid AND a.attnum = k.num ORDER BY k.n),
	co.conperiod
FROM pg_catalog.pg_constraint co
JOIN pg_catalog.pg_class c ON c.oid = co.conrelid
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
JOIN pg_catalog.pg_class fc ON fc.oid = co.confrelid
JOIN pg_catalog.pg_namespace fn ON fn.oid = fc.relnamespace
WHERE co.contype = 'f' AND co.conparentid = 0 AND n.nspname !~ '^pg_(toast|temp_|toast_temp_)'
ORDER BY 2, 3, 1
-- PostgreSQL 19
SELECT co.conname::pg_catalog.text,
	n.nspname::pg_catalog.text, c.relname::pg_catalog.text,
	fn.nspname::pg_catalog.text, fc.relname::pg_catalog.text,
	ARRAY(SELECT a.attname::pg_catalog.text FROM pg_catalog.unnest(co.conkey) WITH ORDINALITY AS k(num, n)
		JOIN pg_catalog.pg_attribute a ON a.attrelid = co.conrelid AND a.attnum = k.num ORDER BY k.n),
	ARRAY(SELECT a.attname::pg_catalog.text FROM pg_catalog.unnest(co.confkey) WITH ORDINALITY AS k(num, n)
		JOIN pg_catalog.pg_attribute a ON a.attrelid = co.confrelid AND a.attnum = k.num ORDER BY k.n),
	co.conperiod
FROM pg_catalog.pg_constraint co
JOIN pg_catalog.pg_class c ON c.oid = co.conrelid
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
JOIN pg_catalog.pg_class fc ON fc.oid = co.confrelid
JOIN pg_catalog.pg_namespace fn ON fn.oid = fc.relnamespace
WHERE co.contype = 'f' AND co.conparentid = 0 AND n.nspname !~ '^pg_(toast|temp_|toast_temp_)'
ORDER BY 2, 3, 1
