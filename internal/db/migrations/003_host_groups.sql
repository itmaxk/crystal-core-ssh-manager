-- Группы серверов. hosts.env_tag хранит имя группы, поэтому переименование
-- группы обновляет и серверы (см. GroupsRepo.Update).
CREATE TABLE IF NOT EXISTS host_groups (
    name       TEXT PRIMARY KEY,
    color      TEXT NOT NULL,
    builtin    INTEGER NOT NULL DEFAULT 0,
    sort_order INTEGER NOT NULL DEFAULT 0
);

INSERT OR IGNORE INTO host_groups (name, color, builtin, sort_order) VALUES
    ('prod',  '#E81123', 1, 0),
    ('stage', '#FFB900', 1, 1),
    ('dev',   '#107C10', 1, 2),
    ('infra', '#0078D4', 1, 3);

-- Нестандартные env_tag из старых или восстановленных баз сохраняем как группы.
INSERT OR IGNORE INTO host_groups (name, color, builtin, sort_order)
SELECT DISTINCT env_tag, '#69797E', 0, 100
FROM hosts
WHERE env_tag <> '' AND env_tag NOT IN (SELECT name FROM host_groups);

-- Страна сервера: ISO 3166-1 alpha-2. country_locked = флаг выбран вручную
-- и автоматическое определение его больше не перезаписывает.
ALTER TABLE hosts ADD COLUMN country_code TEXT NOT NULL DEFAULT '';
ALTER TABLE hosts ADD COLUMN country_locked INTEGER NOT NULL DEFAULT 0;

CREATE INDEX IF NOT EXISTS idx_hosts_env_tag ON hosts(env_tag);
