-- +goose Up
-- Preserve old registrations for history. The API only leases to the current protocol.
ALTER TABLE operations.workers
 DROP CONSTRAINT workers_protocol_check,
 ADD CONSTRAINT workers_protocol_check CHECK (protocol IN (4, 5));

-- +goose Down
ALTER TABLE operations.workers
 DROP CONSTRAINT workers_protocol_check,
 ADD CONSTRAINT workers_protocol_check CHECK (protocol = 4);
