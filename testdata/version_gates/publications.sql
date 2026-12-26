-- PostgreSQL 15
SELECT p.oid, p.pubname::pg_catalog.text, pg_catalog.pg_get_userbyid(p.pubowner)::pg_catalog.text,
	p.puballtables, false, p.pubinsert, p.pubupdate, p.pubdelete, p.pubtruncate, p.pubviaroot,
	COALESCE((NULL::pg_catalog.char)::pg_catalog.text, ''),
	COALESCE(ds.description, '')
FROM pg_catalog.pg_publication p
LEFT JOIN pg_catalog.pg_description ds ON ds.objoid = p.oid
	AND ds.classoid = 'pg_catalog.pg_publication'::pg_catalog.regclass AND ds.objsubid = 0
WHERE true
-- PostgreSQL 16
SELECT p.oid, p.pubname::pg_catalog.text, pg_catalog.pg_get_userbyid(p.pubowner)::pg_catalog.text,
	p.puballtables, false, p.pubinsert, p.pubupdate, p.pubdelete, p.pubtruncate, p.pubviaroot,
	COALESCE((NULL::pg_catalog.char)::pg_catalog.text, ''),
	COALESCE(ds.description, '')
FROM pg_catalog.pg_publication p
LEFT JOIN pg_catalog.pg_description ds ON ds.objoid = p.oid
	AND ds.classoid = 'pg_catalog.pg_publication'::pg_catalog.regclass AND ds.objsubid = 0
WHERE true
-- PostgreSQL 17
SELECT p.oid, p.pubname::pg_catalog.text, pg_catalog.pg_get_userbyid(p.pubowner)::pg_catalog.text,
	p.puballtables, false, p.pubinsert, p.pubupdate, p.pubdelete, p.pubtruncate, p.pubviaroot,
	COALESCE((NULL::pg_catalog.char)::pg_catalog.text, ''),
	COALESCE(ds.description, '')
FROM pg_catalog.pg_publication p
LEFT JOIN pg_catalog.pg_description ds ON ds.objoid = p.oid
	AND ds.classoid = 'pg_catalog.pg_publication'::pg_catalog.regclass AND ds.objsubid = 0
WHERE true
-- PostgreSQL 18
SELECT p.oid, p.pubname::pg_catalog.text, pg_catalog.pg_get_userbyid(p.pubowner)::pg_catalog.text,
	p.puballtables, false, p.pubinsert, p.pubupdate, p.pubdelete, p.pubtruncate, p.pubviaroot,
	COALESCE((p.pubgencols)::pg_catalog.text, ''),
	COALESCE(ds.description, '')
FROM pg_catalog.pg_publication p
LEFT JOIN pg_catalog.pg_description ds ON ds.objoid = p.oid
	AND ds.classoid = 'pg_catalog.pg_publication'::pg_catalog.regclass AND ds.objsubid = 0
WHERE true
-- PostgreSQL 19
SELECT p.oid, p.pubname::pg_catalog.text, pg_catalog.pg_get_userbyid(p.pubowner)::pg_catalog.text,
	p.puballtables, p.puballsequences, p.pubinsert, p.pubupdate, p.pubdelete, p.pubtruncate, p.pubviaroot,
	COALESCE((p.pubgencols)::pg_catalog.text, ''),
	COALESCE(ds.description, '')
FROM pg_catalog.pg_publication p
LEFT JOIN pg_catalog.pg_description ds ON ds.objoid = p.oid
	AND ds.classoid = 'pg_catalog.pg_publication'::pg_catalog.regclass AND ds.objsubid = 0
WHERE true
