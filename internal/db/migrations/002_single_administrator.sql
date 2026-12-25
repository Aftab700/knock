-- Keep the earliest-created administrator on upgrades. Other accounts retain
-- their profiles, Create zones permission, and explicit zone memberships.
LOCK TABLE users IN SHARE ROW EXCLUSIVE MODE;
UPDATE users SET is_administrator = false
WHERE is_administrator AND id <> (
    SELECT id FROM users WHERE is_administrator ORDER BY created_at, id LIMIT 1
);
CREATE UNIQUE INDEX users_single_administrator_idx
    ON users (is_administrator) WHERE is_administrator;
