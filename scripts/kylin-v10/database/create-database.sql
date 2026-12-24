-- 在 MySQL 8.0.32+（8.0 系列）或 8.4 上创建独立数据库。
-- 现场采用其他库名时，DBA 可自行建库，在执行 init.sql 时明确指定库名。
CREATE DATABASE IF NOT EXISTS material_audit
  CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_ai_ci;
