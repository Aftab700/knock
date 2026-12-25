ALTER TABLE rules ADD COLUMN dns_response_position INTEGER NOT NULL DEFAULT 0 CHECK (dns_response_position >= 0);
