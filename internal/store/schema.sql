-- Schema version 2, created by hoshie db init. Older databases are upgraded by migrate.go.
-- Do not edit: schema changes go through migrations.

CREATE TABLE "User" (
    "id" TEXT NOT NULL PRIMARY KEY,
    "globalName" TEXT,
    "createdAt" DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE TABLE "Member" (
    "id" TEXT NOT NULL PRIMARY KEY,
    "userId" TEXT NOT NULL,
    "groupId" TEXT NOT NULL,
    "lumas" INTEGER NOT NULL DEFAULT 0,
    "lumaScraps" INTEGER NOT NULL DEFAULT 0,
    "towerFloors" INTEGER NOT NULL DEFAULT 0,
    "badgeBronze" INTEGER NOT NULL DEFAULT 0,
    "badgeSilver" INTEGER NOT NULL DEFAULT 0,
    "badgeGold" INTEGER NOT NULL DEFAULT 0,
    "badgeSapphire" INTEGER NOT NULL DEFAULT 0,
    "badgeRuby" INTEGER NOT NULL DEFAULT 0,
    "badgeEmerald" INTEGER NOT NULL DEFAULT 0,
    "rollsAvailable" INTEGER NOT NULL DEFAULT 10,
    "nextRollReset" DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    "nextClaimReset" DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    "nextDailyReset" DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT "Member_userId_fkey" FOREIGN KEY ("userId") REFERENCES "User" ("id") ON DELETE CASCADE ON UPDATE CASCADE,
    CONSTRAINT "Member_groupId_fkey" FOREIGN KEY ("groupId") REFERENCES "Group" ("id") ON DELETE CASCADE ON UPDATE CASCADE
);
CREATE TABLE "Harem" (
    "id" TEXT NOT NULL PRIMARY KEY,
    "memberId" TEXT NOT NULL,
    "characterId" INTEGER NOT NULL,
    "customImage" TEXT,
    "alias" TEXT,
    "note" TEXT,
    "isFavorite" BOOLEAN NOT NULL DEFAULT false,
    "keys" INTEGER NOT NULL DEFAULT 0,
    "claimedAt" DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT "Harem_memberId_fkey" FOREIGN KEY ("memberId") REFERENCES "Member" ("id") ON DELETE CASCADE ON UPDATE CASCADE,
    CONSTRAINT "Harem_characterId_fkey" FOREIGN KEY ("characterId") REFERENCES "Character" ("id") ON DELETE CASCADE ON UPDATE CASCADE
);
CREATE TABLE "Wishlist" (
    "id" TEXT NOT NULL PRIMARY KEY,
    "memberId" TEXT NOT NULL,
    "characterId" INTEGER NOT NULL,
    "isFirstWish" BOOLEAN NOT NULL DEFAULT false,
    "createdAt" DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT "Wishlist_memberId_fkey" FOREIGN KEY ("memberId") REFERENCES "Member" ("id") ON DELETE CASCADE ON UPDATE CASCADE,
    CONSTRAINT "Wishlist_characterId_fkey" FOREIGN KEY ("characterId") REFERENCES "Character" ("id") ON DELETE CASCADE ON UPDATE CASCADE
);
CREATE TABLE "Like" (
    "id" TEXT NOT NULL PRIMARY KEY,
    "userId" TEXT NOT NULL,
    "groupId" TEXT NOT NULL,
    "characterId" INTEGER NOT NULL,
    "createdAt" DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT "Like_userId_fkey" FOREIGN KEY ("userId") REFERENCES "User" ("id") ON DELETE CASCADE ON UPDATE CASCADE,
    CONSTRAINT "Like_groupId_fkey" FOREIGN KEY ("groupId") REFERENCES "Group" ("id") ON DELETE CASCADE ON UPDATE CASCADE,
    CONSTRAINT "Like_characterId_fkey" FOREIGN KEY ("characterId") REFERENCES "Character" ("id") ON DELETE CASCADE ON UPDATE CASCADE
);
CREATE TABLE "Character" (
    "id" INTEGER NOT NULL PRIMARY KEY AUTOINCREMENT,
    "description" TEXT,
    "gender" TEXT,
    "age" TEXT,
    "bloodType" TEXT,
    "siteUrl" TEXT,
    "favourites" INTEGER NOT NULL DEFAULT 0,
    "botLikes" INTEGER NOT NULL DEFAULT 0,
    "rarity" TEXT NOT NULL DEFAULT 'Common',
    "imageLarge" TEXT,
    "imageMedium" TEXT,
    "nameFirst" TEXT,
    "nameMiddle" TEXT,
    "nameLast" TEXT,
    "nameFull" TEXT NOT NULL,
    "nameNative" TEXT,
    "nameUserPreferred" TEXT,
    "alternativeNames" TEXT,
    "alternativeSpoiler" TEXT,
    "dobDay" INTEGER,
    "dobMonth" INTEGER,
    "dobYear" INTEGER,
    "mainMedia" TEXT,
    "allMedia" TEXT,
    "createdAt" DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    "updatedAt" DATETIME NOT NULL
);
CREATE TABLE "ActiveDrop" (
    "id" TEXT NOT NULL PRIMARY KEY,
    "groupId" TEXT NOT NULL,
    "userId" TEXT NOT NULL,
    "characterId" INTEGER NOT NULL,
    "createdAt" DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    "expiresAt" DATETIME NOT NULL,
    CONSTRAINT "ActiveDrop_groupId_fkey" FOREIGN KEY ("groupId") REFERENCES "Group" ("id") ON DELETE CASCADE ON UPDATE CASCADE,
    CONSTRAINT "ActiveDrop_userId_fkey" FOREIGN KEY ("userId") REFERENCES "User" ("id") ON DELETE CASCADE ON UPDATE CASCADE,
    CONSTRAINT "ActiveDrop_characterId_fkey" FOREIGN KEY ("characterId") REFERENCES "Character" ("id") ON DELETE CASCADE ON UPDATE CASCADE
);
CREATE TABLE "DisabledSeries" (
    "id" TEXT NOT NULL PRIMARY KEY,
    "groupId" TEXT NOT NULL,
    "series" TEXT NOT NULL,
    "createdAt" DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT "DisabledSeries_groupId_fkey" FOREIGN KEY ("groupId") REFERENCES "Group" ("id") ON DELETE CASCADE ON UPDATE CASCADE
);
CREATE TABLE "AntiDisabled" (
    "id" TEXT NOT NULL PRIMARY KEY,
    "groupId" TEXT NOT NULL,
    "series" TEXT NOT NULL,
    "createdAt" DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT "AntiDisabled_groupId_fkey" FOREIGN KEY ("groupId") REFERENCES "Group" ("id") ON DELETE CASCADE ON UPDATE CASCADE
);
CREATE TABLE "HaremBackup" (
    "id" TEXT NOT NULL PRIMARY KEY,
    "memberId" TEXT NOT NULL,
    "groupId" TEXT NOT NULL,
    "characterId" INTEGER NOT NULL,
    "customImage" TEXT,
    "alias" TEXT,
    "keys" INTEGER NOT NULL DEFAULT 0,
    "deletedAt" DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    "reason" TEXT NOT NULL
);
CREATE TABLE "LumaDrop" (
    "id" TEXT NOT NULL PRIMARY KEY,
    "groupId" TEXT NOT NULL,
    "characterId" INTEGER NOT NULL,
    "lumaValue" INTEGER NOT NULL,
    "expiresAt" DATETIME NOT NULL,
    CONSTRAINT "LumaDrop_groupId_fkey" FOREIGN KEY ("groupId") REFERENCES "Group" ("id") ON DELETE CASCADE ON UPDATE CASCADE,
    CONSTRAINT "LumaDrop_characterId_fkey" FOREIGN KEY ("characterId") REFERENCES "Character" ("id") ON DELETE CASCADE ON UPDATE CASCADE
);
CREATE TABLE "Group" (
    "id" TEXT NOT NULL PRIMARY KEY,
    "name" TEXT,
    "rollsLimit" INTEGER NOT NULL DEFAULT 10,
    "rollResetTimer" INTEGER NOT NULL DEFAULT 60,
    "dailyTimer" INTEGER NOT NULL DEFAULT 20,
    "claimTimer" INTEGER NOT NULL DEFAULT 180,
    "snipeTimer" INTEGER NOT NULL DEFAULT 8,
    "gamemode" INTEGER NOT NULL DEFAULT 1,
    "limroulWaifu" INTEGER NOT NULL DEFAULT 0,
    "limroulHusbando" INTEGER NOT NULL DEFAULT 0,
    "limroulBoth" INTEGER NOT NULL DEFAULT 0,
    "createdAt" DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE UNIQUE INDEX "Member_userId_groupId_key" ON "Member"("userId", "groupId");
CREATE UNIQUE INDEX "Harem_memberId_characterId_key" ON "Harem"("memberId", "characterId");
CREATE UNIQUE INDEX "Wishlist_memberId_characterId_key" ON "Wishlist"("memberId", "characterId");
CREATE UNIQUE INDEX "Like_userId_characterId_groupId_key" ON "Like"("userId", "characterId", "groupId");
CREATE INDEX "ActiveDrop_groupId_idx" ON "ActiveDrop"("groupId");
CREATE INDEX "ActiveDrop_expiresAt_idx" ON "ActiveDrop"("expiresAt");
CREATE UNIQUE INDEX "DisabledSeries_groupId_series_key" ON "DisabledSeries"("groupId", "series");
CREATE UNIQUE INDEX "AntiDisabled_groupId_series_key" ON "AntiDisabled"("groupId", "series");
CREATE INDEX "LumaDrop_groupId_idx" ON "LumaDrop"("groupId");
CREATE INDEX "LumaDrop_expiresAt_idx" ON "LumaDrop"("expiresAt");
