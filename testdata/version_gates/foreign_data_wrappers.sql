-- PostgreSQL 15
SELECT w.oid, w.fdwname::pg_catalog.text,
	pg_catalog.pg_get_userbyid(w.fdwowner)::pg_catalog.text,
	w.oid < 16384, COALESCE(ext.extname::pg_catalog.text, ''),
	CASE WHEN fh.oid IS NULL THEN '{}'
		ELSE ARRAY[fhn.nspname::pg_catalog.text, fh.proname::pg_catalog.text] END, CASE WHEN fv.oid IS NULL THEN '{}'
		ELSE ARRAY[fvn.nspname::pg_catalog.text, fv.proname::pg_catalog.text] END, CASE WHEN fc.oid IS NULL THEN '{}'
		ELSE ARRAY[fcn.nspname::pg_catalog.text, fc.proname::pg_catalog.text] END,
	COALESCE(w.fdwoptions, '{}'),
	w.fdwacl IS NULL,
	p.grantees, p.grantors, p.privileges, p.grantables,
	COALESCE(ds.description, '')
FROM pg_catalog.pg_foreign_data_wrapper w
LEFT JOIN pg_catalog.pg_proc fh ON fh.oid = w.fdwhandler::pg_catalog.oid
LEFT JOIN pg_catalog.pg_namespace fhn ON fhn.oid = fh.pronamespace
LEFT JOIN pg_catalog.pg_proc fv ON fv.oid = w.fdwvalidator::pg_catalog.oid
LEFT JOIN pg_catalog.pg_namespace fvn ON fvn.oid = fv.pronamespace
LEFT JOIN pg_catalog.pg_proc fc ON fc.oid = 0::pg_catalog.oid
LEFT JOIN pg_catalog.pg_namespace fcn ON fcn.oid = fc.pronamespace
LEFT JOIN pg_catalog.pg_depend d ON d.classid = 'pg_catalog.pg_foreign_data_wrapper'::pg_catalog.regclass AND d.objid = w.oid AND d.objsubid = 0
			AND d.refclassid = 'pg_catalog.pg_extension'::pg_catalog.regclass AND d.deptype = 'e'
LEFT JOIN pg_catalog.pg_extension ext ON ext.oid = d.refobjid
LEFT JOIN pg_catalog.pg_description ds ON ds.objoid = w.oid
	AND ds.classoid = 'pg_catalog.pg_foreign_data_wrapper'::pg_catalog.regclass AND ds.objsubid = 0
LEFT JOIN LATERAL (SELECT pg_catalog.array_agg(CASE WHEN a.grantee = 0 THEN '' ELSE pg_catalog.pg_get_userbyid(a.grantee)::pg_catalog.text END ORDER BY a.n),
		pg_catalog.array_agg(pg_catalog.pg_get_userbyid(a.grantor)::pg_catalog.text ORDER BY a.n),
		pg_catalog.array_agg(a.privilege ORDER BY a.n),
		pg_catalog.array_agg(a.grantable ORDER BY a.n)
	FROM pg_catalog.aclexplode(COALESCE(w.fdwacl, pg_catalog.acldefault('F', w.fdwowner))) WITH ORDINALITY AS a(grantor, grantee, privilege, grantable, n)) AS p(grantees, grantors, privileges, grantables) ON true
WHERE true
-- PostgreSQL 16
SELECT w.oid, w.fdwname::pg_catalog.text,
	pg_catalog.pg_get_userbyid(w.fdwowner)::pg_catalog.text,
	w.oid < 16384, COALESCE(ext.extname::pg_catalog.text, ''),
	CASE WHEN fh.oid IS NULL THEN '{}'
		ELSE ARRAY[fhn.nspname::pg_catalog.text, fh.proname::pg_catalog.text] END, CASE WHEN fv.oid IS NULL THEN '{}'
		ELSE ARRAY[fvn.nspname::pg_catalog.text, fv.proname::pg_catalog.text] END, CASE WHEN fc.oid IS NULL THEN '{}'
		ELSE ARRAY[fcn.nspname::pg_catalog.text, fc.proname::pg_catalog.text] END,
	COALESCE(w.fdwoptions, '{}'),
	w.fdwacl IS NULL,
	p.grantees, p.grantors, p.privileges, p.grantables,
	COALESCE(ds.description, '')
FROM pg_catalog.pg_foreign_data_wrapper w
LEFT JOIN pg_catalog.pg_proc fh ON fh.oid = w.fdwhandler::pg_catalog.oid
LEFT JOIN pg_catalog.pg_namespace fhn ON fhn.oid = fh.pronamespace
LEFT JOIN pg_catalog.pg_proc fv ON fv.oid = w.fdwvalidator::pg_catalog.oid
LEFT JOIN pg_catalog.pg_namespace fvn ON fvn.oid = fv.pronamespace
LEFT JOIN pg_catalog.pg_proc fc ON fc.oid = 0::pg_catalog.oid
LEFT JOIN pg_catalog.pg_namespace fcn ON fcn.oid = fc.pronamespace
LEFT JOIN pg_catalog.pg_depend d ON d.classid = 'pg_catalog.pg_foreign_data_wrapper'::pg_catalog.regclass AND d.objid = w.oid AND d.objsubid = 0
			AND d.refclassid = 'pg_catalog.pg_extension'::pg_catalog.regclass AND d.deptype = 'e'
LEFT JOIN pg_catalog.pg_extension ext ON ext.oid = d.refobjid
LEFT JOIN pg_catalog.pg_description ds ON ds.objoid = w.oid
	AND ds.classoid = 'pg_catalog.pg_foreign_data_wrapper'::pg_catalog.regclass AND ds.objsubid = 0
LEFT JOIN LATERAL (SELECT pg_catalog.array_agg(CASE WHEN a.grantee = 0 THEN '' ELSE pg_catalog.pg_get_userbyid(a.grantee)::pg_catalog.text END ORDER BY a.n),
		pg_catalog.array_agg(pg_catalog.pg_get_userbyid(a.grantor)::pg_catalog.text ORDER BY a.n),
		pg_catalog.array_agg(a.privilege ORDER BY a.n),
		pg_catalog.array_agg(a.grantable ORDER BY a.n)
	FROM pg_catalog.aclexplode(COALESCE(w.fdwacl, pg_catalog.acldefault('F', w.fdwowner))) WITH ORDINALITY AS a(grantor, grantee, privilege, grantable, n)) AS p(grantees, grantors, privileges, grantables) ON true
WHERE true
-- PostgreSQL 17
SELECT w.oid, w.fdwname::pg_catalog.text,
	pg_catalog.pg_get_userbyid(w.fdwowner)::pg_catalog.text,
	w.oid < 16384, COALESCE(ext.extname::pg_catalog.text, ''),
	CASE WHEN fh.oid IS NULL THEN '{}'
		ELSE ARRAY[fhn.nspname::pg_catalog.text, fh.proname::pg_catalog.text] END, CASE WHEN fv.oid IS NULL THEN '{}'
		ELSE ARRAY[fvn.nspname::pg_catalog.text, fv.proname::pg_catalog.text] END, CASE WHEN fc.oid IS NULL THEN '{}'
		ELSE ARRAY[fcn.nspname::pg_catalog.text, fc.proname::pg_catalog.text] END,
	COALESCE(w.fdwoptions, '{}'),
	w.fdwacl IS NULL,
	p.grantees, p.grantors, p.privileges, p.grantables,
	COALESCE(ds.description, '')
FROM pg_catalog.pg_foreign_data_wrapper w
LEFT JOIN pg_catalog.pg_proc fh ON fh.oid = w.fdwhandler::pg_catalog.oid
LEFT JOIN pg_catalog.pg_namespace fhn ON fhn.oid = fh.pronamespace
LEFT JOIN pg_catalog.pg_proc fv ON fv.oid = w.fdwvalidator::pg_catalog.oid
LEFT JOIN pg_catalog.pg_namespace fvn ON fvn.oid = fv.pronamespace
LEFT JOIN pg_catalog.pg_proc fc ON fc.oid = 0::pg_catalog.oid
LEFT JOIN pg_catalog.pg_namespace fcn ON fcn.oid = fc.pronamespace
LEFT JOIN pg_catalog.pg_depend d ON d.classid = 'pg_catalog.pg_foreign_data_wrapper'::pg_catalog.regclass AND d.objid = w.oid AND d.objsubid = 0
			AND d.refclassid = 'pg_catalog.pg_extension'::pg_catalog.regclass AND d.deptype = 'e'
LEFT JOIN pg_catalog.pg_extension ext ON ext.oid = d.refobjid
LEFT JOIN pg_catalog.pg_description ds ON ds.objoid = w.oid
	AND ds.classoid = 'pg_catalog.pg_foreign_data_wrapper'::pg_catalog.regclass AND ds.objsubid = 0
LEFT JOIN LATERAL (SELECT pg_catalog.array_agg(CASE WHEN a.grantee = 0 THEN '' ELSE pg_catalog.pg_get_userbyid(a.grantee)::pg_catalog.text END ORDER BY a.n),
		pg_catalog.array_agg(pg_catalog.pg_get_userbyid(a.grantor)::pg_catalog.text ORDER BY a.n),
		pg_catalog.array_agg(a.privilege ORDER BY a.n),
		pg_catalog.array_agg(a.grantable ORDER BY a.n)
	FROM pg_catalog.aclexplode(COALESCE(w.fdwacl, pg_catalog.acldefault('F', w.fdwowner))) WITH ORDINALITY AS a(grantor, grantee, privilege, grantable, n)) AS p(grantees, grantors, privileges, grantables) ON true
WHERE true
-- PostgreSQL 18
SELECT w.oid, w.fdwname::pg_catalog.text,
	pg_catalog.pg_get_userbyid(w.fdwowner)::pg_catalog.text,
	w.oid < 16384, COALESCE(ext.extname::pg_catalog.text, ''),
	CASE WHEN fh.oid IS NULL THEN '{}'
		ELSE ARRAY[fhn.nspname::pg_catalog.text, fh.proname::pg_catalog.text] END, CASE WHEN fv.oid IS NULL THEN '{}'
		ELSE ARRAY[fvn.nspname::pg_catalog.text, fv.proname::pg_catalog.text] END, CASE WHEN fc.oid IS NULL THEN '{}'
		ELSE ARRAY[fcn.nspname::pg_catalog.text, fc.proname::pg_catalog.text] END,
	COALESCE(w.fdwoptions, '{}'),
	w.fdwacl IS NULL,
	p.grantees, p.grantors, p.privileges, p.grantables,
	COALESCE(ds.description, '')
FROM pg_catalog.pg_foreign_data_wrapper w
LEFT JOIN pg_catalog.pg_proc fh ON fh.oid = w.fdwhandler::pg_catalog.oid
LEFT JOIN pg_catalog.pg_namespace fhn ON fhn.oid = fh.pronamespace
LEFT JOIN pg_catalog.pg_proc fv ON fv.oid = w.fdwvalidator::pg_catalog.oid
LEFT JOIN pg_catalog.pg_namespace fvn ON fvn.oid = fv.pronamespace
LEFT JOIN pg_catalog.pg_proc fc ON fc.oid = 0::pg_catalog.oid
LEFT JOIN pg_catalog.pg_namespace fcn ON fcn.oid = fc.pronamespace
LEFT JOIN pg_catalog.pg_depend d ON d.classid = 'pg_catalog.pg_foreign_data_wrapper'::pg_catalog.regclass AND d.objid = w.oid AND d.objsubid = 0
			AND d.refclassid = 'pg_catalog.pg_extension'::pg_catalog.regclass AND d.deptype = 'e'
LEFT JOIN pg_catalog.pg_extension ext ON ext.oid = d.refobjid
LEFT JOIN pg_catalog.pg_description ds ON ds.objoid = w.oid
	AND ds.classoid = 'pg_catalog.pg_foreign_data_wrapper'::pg_catalog.regclass AND ds.objsubid = 0
LEFT JOIN LATERAL (SELECT pg_catalog.array_agg(CASE WHEN a.grantee = 0 THEN '' ELSE pg_catalog.pg_get_userbyid(a.grantee)::pg_catalog.text END ORDER BY a.n),
		pg_catalog.array_agg(pg_catalog.pg_get_userbyid(a.grantor)::pg_catalog.text ORDER BY a.n),
		pg_catalog.array_agg(a.privilege ORDER BY a.n),
		pg_catalog.array_agg(a.grantable ORDER BY a.n)
	FROM pg_catalog.aclexplode(COALESCE(w.fdwacl, pg_catalog.acldefault('F', w.fdwowner))) WITH ORDINALITY AS a(grantor, grantee, privilege, grantable, n)) AS p(grantees, grantors, privileges, grantables) ON true
WHERE true
-- PostgreSQL 19
SELECT w.oid, w.fdwname::pg_catalog.text,
	pg_catalog.pg_get_userbyid(w.fdwowner)::pg_catalog.text,
	w.oid < 16384, COALESCE(ext.extname::pg_catalog.text, ''),
	CASE WHEN fh.oid IS NULL THEN '{}'
		ELSE ARRAY[fhn.nspname::pg_catalog.text, fh.proname::pg_catalog.text] END, CASE WHEN fv.oid IS NULL THEN '{}'
		ELSE ARRAY[fvn.nspname::pg_catalog.text, fv.proname::pg_catalog.text] END, CASE WHEN fc.oid IS NULL THEN '{}'
		ELSE ARRAY[fcn.nspname::pg_catalog.text, fc.proname::pg_catalog.text] END,
	COALESCE(w.fdwoptions, '{}'),
	w.fdwacl IS NULL,
	p.grantees, p.grantors, p.privileges, p.grantables,
	COALESCE(ds.description, '')
FROM pg_catalog.pg_foreign_data_wrapper w
LEFT JOIN pg_catalog.pg_proc fh ON fh.oid = w.fdwhandler::pg_catalog.oid
LEFT JOIN pg_catalog.pg_namespace fhn ON fhn.oid = fh.pronamespace
LEFT JOIN pg_catalog.pg_proc fv ON fv.oid = w.fdwvalidator::pg_catalog.oid
LEFT JOIN pg_catalog.pg_namespace fvn ON fvn.oid = fv.pronamespace
LEFT JOIN pg_catalog.pg_proc fc ON fc.oid = w.fdwconnection::pg_catalog.oid
LEFT JOIN pg_catalog.pg_namespace fcn ON fcn.oid = fc.pronamespace
LEFT JOIN pg_catalog.pg_depend d ON d.classid = 'pg_catalog.pg_foreign_data_wrapper'::pg_catalog.regclass AND d.objid = w.oid AND d.objsubid = 0
			AND d.refclassid = 'pg_catalog.pg_extension'::pg_catalog.regclass AND d.deptype = 'e'
LEFT JOIN pg_catalog.pg_extension ext ON ext.oid = d.refobjid
LEFT JOIN pg_catalog.pg_description ds ON ds.objoid = w.oid
	AND ds.classoid = 'pg_catalog.pg_foreign_data_wrapper'::pg_catalog.regclass AND ds.objsubid = 0
LEFT JOIN LATERAL (SELECT pg_catalog.array_agg(CASE WHEN a.grantee = 0 THEN '' ELSE pg_catalog.pg_get_userbyid(a.grantee)::pg_catalog.text END ORDER BY a.n),
		pg_catalog.array_agg(pg_catalog.pg_get_userbyid(a.grantor)::pg_catalog.text ORDER BY a.n),
		pg_catalog.array_agg(a.privilege ORDER BY a.n),
		pg_catalog.array_agg(a.grantable ORDER BY a.n)
	FROM pg_catalog.aclexplode(COALESCE(w.fdwacl, pg_catalog.acldefault('F', w.fdwowner))) WITH ORDINALITY AS a(grantor, grantee, privilege, grantable, n)) AS p(grantees, grantors, privileges, grantables) ON true
WHERE true
