-- PostgreSQL 15
SELECT ss.oid, ss.subname::pg_catalog.text, ss.subdbid, db.datname::pg_catalog.text,
	pg_catalog.pg_get_userbyid(ss.subowner)::pg_catalog.text, ss.subenabled, ss.subpublications,
	COALESCE(ss.subslotname::pg_catalog.text, ''), ss.subconninfo, ss.subsynccommit, ss.subbinary,
	ss.substream::pg_catalog.text, ss.subtwophasestate::pg_catalog.text, ss.subdisableonerr,
	ss.subskiplsn::pg_catalog.text,
	false, false,
	COALESCE(NULL::pg_catalog.text, ''),
	false,
	0::pg_catalog.oid, COALESCE(fs.srvname::pg_catalog.text, ''),
	false, 0,
	false,
	COALESCE(NULL::pg_catalog.text, ''),
	COALESCE(ds.description, '')
FROM pg_catalog.pg_subscription ss
JOIN pg_catalog.pg_database db ON db.oid = ss.subdbid
LEFT JOIN pg_catalog.pg_foreign_server fs ON fs.oid = 0::pg_catalog.oid
	AND db.datname = pg_catalog.current_database()
LEFT JOIN pg_catalog.pg_description ds ON ds.objoid = ss.oid
	AND ds.classoid = 'pg_catalog.pg_subscription'::pg_catalog.regclass AND ds.objsubid = 0
WHERE true
-- PostgreSQL 16
SELECT ss.oid, ss.subname::pg_catalog.text, ss.subdbid, db.datname::pg_catalog.text,
	pg_catalog.pg_get_userbyid(ss.subowner)::pg_catalog.text, ss.subenabled, ss.subpublications,
	COALESCE(ss.subslotname::pg_catalog.text, ''), ss.subconninfo, ss.subsynccommit, ss.subbinary,
	ss.substream::pg_catalog.text, ss.subtwophasestate::pg_catalog.text, ss.subdisableonerr,
	ss.subskiplsn::pg_catalog.text,
	ss.subpasswordrequired, ss.subrunasowner,
	COALESCE(ss.suborigin, ''),
	false,
	0::pg_catalog.oid, COALESCE(fs.srvname::pg_catalog.text, ''),
	false, 0,
	false,
	COALESCE(NULL::pg_catalog.text, ''),
	COALESCE(ds.description, '')
FROM pg_catalog.pg_subscription ss
JOIN pg_catalog.pg_database db ON db.oid = ss.subdbid
LEFT JOIN pg_catalog.pg_foreign_server fs ON fs.oid = 0::pg_catalog.oid
	AND db.datname = pg_catalog.current_database()
LEFT JOIN pg_catalog.pg_description ds ON ds.objoid = ss.oid
	AND ds.classoid = 'pg_catalog.pg_subscription'::pg_catalog.regclass AND ds.objsubid = 0
WHERE true
-- PostgreSQL 17
SELECT ss.oid, ss.subname::pg_catalog.text, ss.subdbid, db.datname::pg_catalog.text,
	pg_catalog.pg_get_userbyid(ss.subowner)::pg_catalog.text, ss.subenabled, ss.subpublications,
	COALESCE(ss.subslotname::pg_catalog.text, ''), ss.subconninfo, ss.subsynccommit, ss.subbinary,
	ss.substream::pg_catalog.text, ss.subtwophasestate::pg_catalog.text, ss.subdisableonerr,
	ss.subskiplsn::pg_catalog.text,
	ss.subpasswordrequired, ss.subrunasowner,
	COALESCE(ss.suborigin, ''),
	ss.subfailover,
	0::pg_catalog.oid, COALESCE(fs.srvname::pg_catalog.text, ''),
	false, 0,
	false,
	COALESCE(NULL::pg_catalog.text, ''),
	COALESCE(ds.description, '')
FROM pg_catalog.pg_subscription ss
JOIN pg_catalog.pg_database db ON db.oid = ss.subdbid
LEFT JOIN pg_catalog.pg_foreign_server fs ON fs.oid = 0::pg_catalog.oid
	AND db.datname = pg_catalog.current_database()
LEFT JOIN pg_catalog.pg_description ds ON ds.objoid = ss.oid
	AND ds.classoid = 'pg_catalog.pg_subscription'::pg_catalog.regclass AND ds.objsubid = 0
WHERE true
-- PostgreSQL 18
SELECT ss.oid, ss.subname::pg_catalog.text, ss.subdbid, db.datname::pg_catalog.text,
	pg_catalog.pg_get_userbyid(ss.subowner)::pg_catalog.text, ss.subenabled, ss.subpublications,
	COALESCE(ss.subslotname::pg_catalog.text, ''), ss.subconninfo, ss.subsynccommit, ss.subbinary,
	ss.substream::pg_catalog.text, ss.subtwophasestate::pg_catalog.text, ss.subdisableonerr,
	ss.subskiplsn::pg_catalog.text,
	ss.subpasswordrequired, ss.subrunasowner,
	COALESCE(ss.suborigin, ''),
	ss.subfailover,
	0::pg_catalog.oid, COALESCE(fs.srvname::pg_catalog.text, ''),
	false, 0,
	false,
	COALESCE(NULL::pg_catalog.text, ''),
	COALESCE(ds.description, '')
FROM pg_catalog.pg_subscription ss
JOIN pg_catalog.pg_database db ON db.oid = ss.subdbid
LEFT JOIN pg_catalog.pg_foreign_server fs ON fs.oid = 0::pg_catalog.oid
	AND db.datname = pg_catalog.current_database()
LEFT JOIN pg_catalog.pg_description ds ON ds.objoid = ss.oid
	AND ds.classoid = 'pg_catalog.pg_subscription'::pg_catalog.regclass AND ds.objsubid = 0
WHERE true
-- PostgreSQL 19
SELECT ss.oid, ss.subname::pg_catalog.text, ss.subdbid, db.datname::pg_catalog.text,
	pg_catalog.pg_get_userbyid(ss.subowner)::pg_catalog.text, ss.subenabled, ss.subpublications,
	COALESCE(ss.subslotname::pg_catalog.text, ''), ss.subconninfo, ss.subsynccommit, ss.subbinary,
	ss.substream::pg_catalog.text, ss.subtwophasestate::pg_catalog.text, ss.subdisableonerr,
	ss.subskiplsn::pg_catalog.text,
	ss.subpasswordrequired, ss.subrunasowner,
	COALESCE(ss.suborigin, ''),
	ss.subfailover,
	ss.subserver, COALESCE(fs.srvname::pg_catalog.text, ''),
	ss.subretaindeadtuples, ss.submaxretention,
	ss.subretentionactive,
	COALESCE(ss.subwalrcvtimeout, ''),
	COALESCE(ds.description, '')
FROM pg_catalog.pg_subscription ss
JOIN pg_catalog.pg_database db ON db.oid = ss.subdbid
LEFT JOIN pg_catalog.pg_foreign_server fs ON fs.oid = ss.subserver
	AND db.datname = pg_catalog.current_database()
LEFT JOIN pg_catalog.pg_description ds ON ds.objoid = ss.oid
	AND ds.classoid = 'pg_catalog.pg_subscription'::pg_catalog.regclass AND ds.objsubid = 0
WHERE true
