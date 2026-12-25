ALTER TABLE events ADD COLUMN starred BOOLEAN NOT NULL DEFAULT FALSE;
CREATE INDEX events_zone_starred_idx ON events (zone, id DESC) WHERE starred;
