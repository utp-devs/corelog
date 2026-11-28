-- Issue ranks are compared as plain bytes by the application (lexicographic ranks generated in Go).
-- A column with the database default collation orders by the operating system locale instead, which differs
-- between musl (Alpine images) and glibc (Debian images). Pinning the column to the "C" collation makes every
-- ORDER BY, comparison and index on rank independent of the image the database runs on.
ALTER TABLE issues ALTER COLUMN rank TYPE VARCHAR(64) COLLATE "C";
