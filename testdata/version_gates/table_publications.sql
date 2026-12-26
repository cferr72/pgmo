-- PostgreSQL 15
SELECT p.pubname::pg_catalog.text,
	false, false,
	pg_catalog.array_agg(a.attname::pg_catalog.text ORDER BY a.attnum) FILTER (WHERE a.attnum IS NOT NULL),
	COALESCE(pg_catalog.pg_get_expr(pr.prqual, pr.prrelid), '')
FROM pg_catalog.pg_publication_rel pr
JOIN pg_catalog.pg_publication p ON p.oid = pr.prpubid
LEFT JOIN pg_catalog.pg_attribute a ON a.attrelid = pr.prrelid AND a.attnum = ANY (pr.prattrs)
WHERE pr.prrelid = $1
GROUP BY p.oid, p.pubname, pr.oid, pr.prqual, pr.prrelid
ORDER BY p.pubname
-- PostgreSQL 16
SELECT p.pubname::pg_catalog.text,
	false, false,
	pg_catalog.array_agg(a.attname::pg_catalog.text ORDER BY a.attnum) FILTER (WHERE a.attnum IS NOT NULL),
	COALESCE(pg_catalog.pg_get_expr(pr.prqual, pr.prrelid), '')
FROM pg_catalog.pg_publication_rel pr
JOIN pg_catalog.pg_publication p ON p.oid = pr.prpubid
LEFT JOIN pg_catalog.pg_attribute a ON a.attrelid = pr.prrelid AND a.attnum = ANY (pr.prattrs)
WHERE pr.prrelid = $1
GROUP BY p.oid, p.pubname, pr.oid, pr.prqual, pr.prrelid
ORDER BY p.pubname
-- PostgreSQL 17
SELECT p.pubname::pg_catalog.text,
	false, false,
	pg_catalog.array_agg(a.attname::pg_catalog.text ORDER BY a.attnum) FILTER (WHERE a.attnum IS NOT NULL),
	COALESCE(pg_catalog.pg_get_expr(pr.prqual, pr.prrelid), '')
FROM pg_catalog.pg_publication_rel pr
JOIN pg_catalog.pg_publication p ON p.oid = pr.prpubid
LEFT JOIN pg_catalog.pg_attribute a ON a.attrelid = pr.prrelid AND a.attnum = ANY (pr.prattrs)
WHERE pr.prrelid = $1
GROUP BY p.oid, p.pubname, pr.oid, pr.prqual, pr.prrelid
ORDER BY p.pubname
-- PostgreSQL 18
SELECT p.pubname::pg_catalog.text,
	false, false,
	pg_catalog.array_agg(a.attname::pg_catalog.text ORDER BY a.attnum) FILTER (WHERE a.attnum IS NOT NULL),
	COALESCE(pg_catalog.pg_get_expr(pr.prqual, pr.prrelid), '')
FROM pg_catalog.pg_publication_rel pr
JOIN pg_catalog.pg_publication p ON p.oid = pr.prpubid
LEFT JOIN pg_catalog.pg_attribute a ON a.attrelid = pr.prrelid AND a.attnum = ANY (pr.prattrs)
WHERE pr.prrelid = $1
GROUP BY p.oid, p.pubname, pr.oid, pr.prqual, pr.prrelid
ORDER BY p.pubname
-- PostgreSQL 19
SELECT p.pubname::pg_catalog.text,
	pr.prexcept, p.puballsequences,
	pg_catalog.array_agg(a.attname::pg_catalog.text ORDER BY a.attnum) FILTER (WHERE a.attnum IS NOT NULL),
	COALESCE(pg_catalog.pg_get_expr(pr.prqual, pr.prrelid), '')
FROM pg_catalog.pg_publication_rel pr
JOIN pg_catalog.pg_publication p ON p.oid = pr.prpubid
LEFT JOIN pg_catalog.pg_attribute a ON a.attrelid = pr.prrelid AND a.attnum = ANY (pr.prattrs)
WHERE pr.prrelid = $1
GROUP BY p.oid, p.pubname, pr.oid, pr.prqual, pr.prrelid
ORDER BY p.pubname
