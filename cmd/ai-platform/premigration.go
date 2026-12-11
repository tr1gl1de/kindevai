package main

import (
	"fmt"
	"strconv"
)

// maxPreMigrationBackups bounds --pre-migration-backups (each backup is a full copy of the database).
const maxPreMigrationBackups = 100

// preMigrationBackups parses --pre-migration-backups (KIN-230) into bootstrap.Options.PreMigrationBackups: 1..100
// copies are kept, 0 takes none (negative for bootstrap).
func preMigrationBackups(s string) (int, error) {
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 || n > maxPreMigrationBackups {
		return 0, fmt.Errorf("--pre-migration-backups: %q is not a whole number from 0 to %d", s, maxPreMigrationBackups)
	}
	if n == 0 {
		return -1, nil
	}
	return n, nil
}
