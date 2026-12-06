package store

import (
	"context"
	"fmt"

	serrors "github.com/Irithell/hoshie/internal/errors"
)

// migrateV2 renames the currency of schema 1 (user_version 0 or 1) to lumas. This is the
// only place that still knows the old names. The drop table is rebuilt so its index and constraint names change too.
var migrateV2 = []string{
	`ALTER TABLE "Member" RENAME COLUMN "kakera" TO "lumas"`,
	`ALTER TABLE "Member" RENAME COLUMN "kakeraScraps" TO "lumaScraps"`,
	`CREATE TABLE "LumaDrop" (
    "id" TEXT NOT NULL PRIMARY KEY,
    "groupId" TEXT NOT NULL,
    "characterId" INTEGER NOT NULL,
    "lumaValue" INTEGER NOT NULL,
    "expiresAt" DATETIME NOT NULL,
    CONSTRAINT "LumaDrop_groupId_fkey" FOREIGN KEY ("groupId") REFERENCES "Group" ("id") ON DELETE CASCADE ON UPDATE CASCADE,
    CONSTRAINT "LumaDrop_characterId_fkey" FOREIGN KEY ("characterId") REFERENCES "Character" ("id") ON DELETE CASCADE ON UPDATE CASCADE
)`,
	`INSERT INTO "LumaDrop" ("id", "groupId", "characterId", "lumaValue", "expiresAt")
    SELECT "id", "groupId", "characterId", "kakeraValue", "expiresAt" FROM "KakeraDrop"`,
	`DROP TABLE "KakeraDrop"`,
	`CREATE INDEX "LumaDrop_groupId_idx" ON "LumaDrop"("groupId")`,
	`CREATE INDEX "LumaDrop_expiresAt_idx" ON "LumaDrop"("expiresAt")`,
}

// Migrate upgrades a database opened with Options.Migrate to SchemaVersion. It first writes a copy of the database
// to backup (which must not exist), then migrates in one transaction: on any error nothing changes. It returns the
// version the database had; a database that is already current is left alone and needs no backup.
func (s *Store) Migrate(ctx context.Context, backup string) (from int, err error) {
	if s.version == SchemaVersion {
		return SchemaVersion, nil
	}
	if err := s.Backup(ctx, backup); err != nil {
		return s.version, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return s.version, serrors.Wrap(serrors.CodeStoreIO, "cannot migrate the database", err)
	}
	defer tx.Rollback()
	for _, stmt := range append(migrateV2, fmt.Sprintf("PRAGMA user_version = %d", SchemaVersion)) {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return s.version, serrors.Wrap(serrors.CodeStoreIO, "cannot migrate the database", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return s.version, serrors.Wrap(serrors.CodeStoreIO, "cannot migrate the database", err)
	}
	from = s.version
	s.version = SchemaVersion
	return from, s.checkColumns(ctx)
}
