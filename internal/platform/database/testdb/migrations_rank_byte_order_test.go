package testdb_test

import "testing"

// TestMigrationsRankByteOrderRoundTrip checks that issue ranks use the "C" collation after the migration and fall
// back to the default one after the down migration, so the ordering no longer depends on the database image.
func TestMigrationsRankByteOrderRoundTrip(t *testing.T) {
	env := newOrgMigEnv(t)
	env.applyRange(t, 1, 60)

	byteOrdered := func() int {
		return countOrgMigWhere(t, env.pool, `information_schema.columns`,
			`table_schema = current_schema() AND table_name = 'issues' AND column_name = 'rank' AND collation_name = 'C'`)
	}
	if got := byteOrdered(); got != 1 {
		t.Fatalf("rank uses the C collation after up = %d, want 1", got)
	}

	env.runFile(t, 60, ".down.sql")
	if got := byteOrdered(); got != 0 {
		t.Fatalf("rank uses the C collation after down = %d, want 0", got)
	}
	env.runFile(t, 60, ".up.sql")
	if got := byteOrdered(); got != 1 {
		t.Fatalf("rank uses the C collation after up again = %d, want 1", got)
	}
}
