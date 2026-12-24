CREATE TABLE IF NOT EXISTS schema_migrations (
 version INT UNSIGNED PRIMARY KEY, checksum CHAR(64) NOT NULL, applied_at DATETIME(6) NOT NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
CREATE TABLE IF NOT EXISTS users (
 id CHAR(32) PRIMARY KEY, username VARCHAR(100) NOT NULL UNIQUE, display_name VARCHAR(150) NOT NULL, password_hash VARCHAR(100) NOT NULL, role VARCHAR(12) NOT NULL, status VARCHAR(12) NOT NULL, created_at DATETIME(6) NOT NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
CREATE TABLE IF NOT EXISTS sessions (
 token_hash CHAR(64) PRIMARY KEY, user_id CHAR(32) NOT NULL, expires_at DATETIME(6) NOT NULL, absolute_at DATETIME(6) NOT NULL, revoked BOOLEAN NOT NULL DEFAULT FALSE, INDEX(user_id), FOREIGN KEY(user_id) REFERENCES users(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
CREATE TABLE IF NOT EXISTS entities (
 id CHAR(32) PRIMARY KEY, owner_id CHAR(32) NOT NULL, kind VARCHAR(20) NOT NULL, parent_id CHAR(32) NOT NULL DEFAULT '', name VARCHAR(255) NOT NULL, body JSON NOT NULL, created_at DATETIME(6) NOT NULL, updated_at DATETIME(6) NOT NULL,
 INDEX(owner_id,kind,parent_id), INDEX(owner_id,kind,name), FOREIGN KEY(owner_id) REFERENCES users(id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
CREATE TABLE IF NOT EXISTS parses (
 id CHAR(32) PRIMARY KEY, owner_id CHAR(32) NOT NULL, material_id CHAR(32) NOT NULL, sha256 CHAR(64) NOT NULL, body LONGTEXT NOT NULL, created_at DATETIME(6) NOT NULL, INDEX(owner_id,material_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
CREATE TABLE IF NOT EXISTS operations (
 id CHAR(32) PRIMARY KEY, owner_id CHAR(32) NOT NULL, type VARCHAR(16) NOT NULL, title VARCHAR(255) NOT NULL, status VARCHAR(20) NOT NULL, audit_id CHAR(32) NOT NULL DEFAULT '', parent_id CHAR(32) NOT NULL DEFAULT '', body JSON NOT NULL,
 created_at DATETIME(6) NOT NULL, updated_at DATETIME(6) NOT NULL, deleted_at DATETIME(6) NULL, INDEX(status,created_at), INDEX(owner_id,deleted_at,created_at), INDEX(owner_id,audit_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
CREATE TABLE IF NOT EXISTS audits (
 id CHAR(32) PRIMARY KEY, owner_id CHAR(32) NOT NULL, operation_id CHAR(32) NOT NULL UNIQUE, parent_id CHAR(32) NOT NULL DEFAULT '', body JSON NOT NULL, created_at DATETIME(6) NOT NULL, INDEX(owner_id,parent_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
CREATE TABLE IF NOT EXISTS submissions (
 owner_id CHAR(32) NOT NULL, scope VARCHAR(80) NOT NULL, request_key VARCHAR(100) NOT NULL, digest CHAR(64) NOT NULL, audit_id CHAR(32) NOT NULL, operation_id CHAR(32) NOT NULL, PRIMARY KEY(owner_id,scope,request_key), INDEX(operation_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
