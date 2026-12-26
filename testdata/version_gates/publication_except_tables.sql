-- PostgreSQL 15
SELECT c.oid, n.nspname::pg_catalog.text, c.relname::pg_catalog.text,
	pg_catalog.array_agg(a.attname::pg_catalog.text ORDER BY a.attnum) FILTER (WHERE a.attnum IS NOT NULL),
	COALESCE(pg_catalog.pg_get_expr(pr.prqual, pr.prrelid), '')
FROM pg_catalog.pg_publication_rel pr
JOIN pg_catalog.pg_publication p ON p.oid = pr.prpubid
JOIN pg_catalog.pg_class c ON c.oid = pr.prrelid
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
LEFT JOIN pg_catalog.pg_attribute a ON a.attrelid = pr.prrelid AND a.attnum = ANY (pr.prattrs)
WHERE p.pubname = $1::pg_catalog.text AND false
GROUP BY c.oid, n.nspname, c.relname, pr.prqual, pr.prrelid
ORDER BY n.nspname, c.relname
-- PostgreSQL 16
SELECT c.oid, n.nspname::pg_catalog.text, c.relname::pg_catalog.text,
	pg_catalog.array_agg(a.attname::pg_catalog.text ORDER BY a.attnum) FILTER (WHERE a.attnum IS NOT NULL),
	COALESCE(pg_catalog.pg_get_expr(pr.prqual, pr.prrelid), '')
FROM pg_catalog.pg_publication_rel pr
JOIN pg_catalog.pg_publication p ON p.oid = pr.prpubid
JOIN pg_catalog.pg_class c ON c.oid = pr.prrelid
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
LEFT JOIN pg_catalog.pg_attribute a ON a.attrelid = pr.prrelid AND a.attnum = ANY (pr.prattrs)
WHERE p.pubname = $1::pg_catalog.text AND false
GROUP BY c.oid, n.nspname, c.relname, pr.prqual, pr.prrelid
ORDER BY n.nspname, c.relname
-- PostgreSQL 17
SELECT c.oid, n.nspname::pg_catalog.text, c.relname::pg_catalog.text,
	pg_catalog.array_agg(a.attname::pg_catalog.text ORDER BY a.attnum) FILTER (WHERE a.attnum IS NOT NULL),
	COALESCE(pg_catalog.pg_get_expr(pr.prqual, pr.prrelid), '')
FROM pg_catalog.pg_publication_rel pr
JOIN pg_catalog.pg_publication p ON p.oid = pr.prpubid
JOIN pg_catalog.pg_class c ON c.oid = pr.prrelid
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
LEFT JOIN pg_catalog.pg_attribute a ON a.attrelid = pr.prrelid AND a.attnum = ANY (pr.prattrs)
WHERE p.pubname = $1::pg_catalog.text AND false
GROUP BY c.oid, n.nspname, c.relname, pr.prqual, pr.prrelid
ORDER BY n.nspname, c.relname
-- PostgreSQL 18
SELECT c.oid, n.nspname::pg_catalog.text, c.relname::pg_catalog.text,
	pg_catalog.array_agg(a.attname::pg_catalog.text ORDER BY a.attnum) FILTER (WHERE a.attnum IS NOT NULL),
	COALESCE(pg_catalog.pg_get_expr(pr.prqual, pr.prrelid), '')
FROM pg_catalog.pg_publication_rel pr
JOIN pg_catalog.pg_publication p ON p.oid = pr.prpubid
JOIN pg_catalog.pg_class c ON c.oid = pr.prrelid
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
LEFT JOIN pg_catalog.pg_attribute a ON a.attrelid = pr.prrelid AND a.attnum = ANY (pr.prattrs)
WHERE p.pubname = $1::pg_catalog.text AND false
GROUP BY c.oid, n.nspname, c.relname, pr.prqual, pr.prrelid
ORDER BY n.nspname, c.relname
-- PostgreSQL 19
SELECT c.oid, n.nspname::pg_catalog.text, c.relname::pg_catalog.text,
	pg_catalog.array_agg(a.attname::pg_catalog.text ORDER BY a.attnum) FILTER (WHERE a.attnum IS NOT NULL),
	COALESCE(pg_catalog.pg_get_expr(pr.prqual, pr.prrelid), '')
FROM pg_catalog.pg_publication_rel pr
JOIN pg_catalog.pg_publication p ON p.oid = pr.prpubid
JOIN pg_catalog.pg_class c ON c.oid = pr.prrelid
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
LEFT JOIN pg_catalog.pg_attribute a ON a.attrelid = pr.prrelid AND a.attnum = ANY (pr.prattrs)
WHERE p.pubname = $1::pg_catalog.text AND pr.prexcept
GROUP BY c.oid, n.nspname, c.relname, pr.prqual, pr.prrelid
ORDER BY n.nspname, c.relname
