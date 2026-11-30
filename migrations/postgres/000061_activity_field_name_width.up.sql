-- Custom field activities are named "custom.cf_<32 hex digits>" (42 characters), which does not fit the original
-- VARCHAR(40) of activities.field_name and made every transition on such a field fail with a 500.
-- Widening a varchar is a catalog-only change in PostgreSQL and is a no-op when the width is already 100.
ALTER TABLE activities ALTER COLUMN field_name TYPE VARCHAR(100);
