-- PostgreSQL 15
SELECT COALESCE(NULL::pg_catalog.text, ''), COALESCE(h.line_number, 0),
	COALESCE(h.type, ''), COALESCE(h.database, '{}'), COALESCE(h.user_name, '{}'), COALESCE(h.address, ''), COALESCE(h.netmask, ''),
	COALESCE(h.auth_method, ''), COALESCE(h.options, '{}'), COALESCE(h.error, '')
FROM pg_catalog.pg_hba_file_rules h
-- PostgreSQL 16
SELECT COALESCE(h.file_name, ''), COALESCE(h.line_number, 0),
	COALESCE(h.type, ''), COALESCE(h.database, '{}'), COALESCE(h.user_name, '{}'), COALESCE(h.address, ''), COALESCE(h.netmask, ''),
	COALESCE(h.auth_method, ''), COALESCE(h.options, '{}'), COALESCE(h.error, '')
FROM pg_catalog.pg_hba_file_rules h
-- PostgreSQL 17
SELECT COALESCE(h.file_name, ''), COALESCE(h.line_number, 0),
	COALESCE(h.type, ''), COALESCE(h.database, '{}'), COALESCE(h.user_name, '{}'), COALESCE(h.address, ''), COALESCE(h.netmask, ''),
	COALESCE(h.auth_method, ''), COALESCE(h.options, '{}'), COALESCE(h.error, '')
FROM pg_catalog.pg_hba_file_rules h
-- PostgreSQL 18
SELECT COALESCE(h.file_name, ''), COALESCE(h.line_number, 0),
	COALESCE(h.type, ''), COALESCE(h.database, '{}'), COALESCE(h.user_name, '{}'), COALESCE(h.address, ''), COALESCE(h.netmask, ''),
	COALESCE(h.auth_method, ''), COALESCE(h.options, '{}'), COALESCE(h.error, '')
FROM pg_catalog.pg_hba_file_rules h
-- PostgreSQL 19
SELECT COALESCE(h.file_name, ''), COALESCE(h.line_number, 0),
	COALESCE(h.type, ''), COALESCE(h.database, '{}'), COALESCE(h.user_name, '{}'), COALESCE(h.address, ''), COALESCE(h.netmask, ''),
	COALESCE(h.auth_method, ''), COALESCE(h.options, '{}'), COALESCE(h.error, '')
FROM pg_catalog.pg_hba_file_rules h
