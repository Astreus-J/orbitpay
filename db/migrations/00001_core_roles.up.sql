-- The role the API connects as. It is a NOLOGIN group role: the deployment creates the login
-- user (with its own password, which never appears in a migration) and makes it a member:
--   CREATE ROLE orbitpay_app LOGIN PASSWORD '...' IN ROLE orbitpay_api;
-- Each migration grants this role exactly what the API needs on the tables it creates. Nothing
-- is granted by default, and the role cannot create objects, so it cannot add a table or a
-- trigger of its own. Creating a role needs CREATEROLE (or a superuser) on the migrating role.
DO $$
BEGIN
	IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'orbitpay_api') THEN
		-- Roles belong to the cluster, not to a database: two migrations that run at the same moment
		-- on two databases can both get here, and the second CREATE ROLE then fails.
		BEGIN
			CREATE ROLE orbitpay_api NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS;
		EXCEPTION WHEN duplicate_object OR unique_violation THEN
			NULL;
		END;
	END IF;
END
$$;

REVOKE CREATE ON SCHEMA public FROM PUBLIC;
GRANT USAGE ON SCHEMA public TO orbitpay_api;
