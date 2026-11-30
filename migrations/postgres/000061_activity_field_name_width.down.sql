-- Fails with a "value too long" error when activities already hold field names longer than 40 characters.
-- Those rows must be removed or shortened before this migration is reverted.
ALTER TABLE activities ALTER COLUMN field_name TYPE VARCHAR(40);
