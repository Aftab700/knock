ALTER TABLE zones
    ADD COLUMN retention_days INTEGER NOT NULL DEFAULT 0 CHECK (retention_days BETWEEN 0 AND 36500),
    ADD COLUMN retention_count INTEGER NOT NULL DEFAULT 0 CHECK (retention_count BETWEEN 0 AND 1000000);

CREATE INDEX zones_retention_idx ON zones (id)
    WHERE retention_days > 0 OR retention_count > 0;
CREATE INDEX events_zone_created_at_idx ON events (zone, created_at, id);
