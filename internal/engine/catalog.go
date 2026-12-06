package engine

import (
	"context"
	"database/sql"
	"strings"

	serrors "github.com/Irithell/hoshie/internal/errors"
)

// Pool selects the characters a roll draws from.
type Pool string

const (
	PoolWaifu    Pool = "wa" // female characters
	PoolHusbando Pool = "ha" // male characters
	PoolMixed    Pool = "m"  // every character
)

// ParsePool validates a pool name.
func ParsePool(s string) (Pool, error) {
	switch p := Pool(strings.ToLower(s)); p {
	case PoolWaifu, PoolHusbando, PoolMixed:
		return p, nil
	}
	return "", serrors.New(serrors.CodeInvalidInput, "roll type must be wa, ha or m")
}

type catalogEntry struct {
	id    int64
	media string // main media, lower-cased; "unknown" when missing
}

// Catalog is the in-memory draw pool, most popular first, as the original cache:
// ordered by favourites, then bot likes (then id, so ties are deterministic).
type Catalog struct {
	pools map[Pool][]catalogEntry
}

// LoadCatalog reads the characters the draw needs.
func LoadCatalog(ctx context.Context, db *sql.DB) (*Catalog, error) {
	rows, err := db.QueryContext(ctx, `SELECT "id", "gender", "mainMedia" FROM "Character"
		ORDER BY "favourites" DESC, "botLikes" DESC, "id" ASC`)
	if err != nil {
		return nil, serrors.Wrap(serrors.CodeStoreIO, "cannot read the character catalog", err)
	}
	defer rows.Close()
	c := &Catalog{pools: map[Pool][]catalogEntry{}}
	for rows.Next() {
		var id int64
		var gender, media sql.NullString
		if err := rows.Scan(&id, &gender, &media); err != nil {
			return nil, serrors.Wrap(serrors.CodeStoreIO, "cannot read the character catalog", err)
		}
		e := catalogEntry{id: id, media: "unknown"}
		if media.Valid && media.String != "" {
			e.media = strings.ToLower(media.String)
		}
		c.pools[PoolMixed] = append(c.pools[PoolMixed], e)
		switch strings.ToLower(gender.String) {
		case "female":
			c.pools[PoolWaifu] = append(c.pools[PoolWaifu], e)
		case "male":
			c.pools[PoolHusbando] = append(c.pools[PoolHusbando], e)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, serrors.Wrap(serrors.CodeStoreIO, "cannot read the character catalog", err)
	}
	return c, nil
}

// Size returns how many characters pool holds.
func (c *Catalog) Size(p Pool) int { return len(c.pools[p]) }

// DrawRules are the group settings that narrow a draw.
type DrawRules struct {
	Gamemode        int64 // 2 limits each pool to its most popular characters
	LimroulWaifu    int64
	LimroulHusbando int64
	LimroulBoth     int64
	Disabled        []string // series excluded from the draw
	AntiDisabled    []string // series kept even when also disabled
}

// Rand is the randomness the game needs; tests pass a seeded or scripted source.
// *math/rand/v2.Rand satisfies it.
type Rand interface {
	IntN(n int) int
	Float64() float64
}

// Draw picks a character id from pool under the group's rules. ok is false when
// the rules leave nothing to draw.
func (c *Catalog) Draw(p Pool, rules DrawRules, rng Rand) (id int64, ok bool) {
	pool := c.pools[p]
	if rules.Gamemode == 2 {
		limit := map[Pool]int64{PoolWaifu: rules.LimroulWaifu, PoolHusbando: rules.LimroulHusbando, PoolMixed: rules.LimroulBoth}[p]
		if limit > 0 && limit < int64(len(pool)) {
			pool = pool[:limit]
		}
	}
	if len(rules.Disabled) > 0 {
		disabled := lowerSet(rules.Disabled)
		anti := lowerSet(rules.AntiDisabled)
		kept := make([]catalogEntry, 0, len(pool))
		for _, e := range pool {
			if anti[e.media] || !disabled[e.media] {
				kept = append(kept, e)
			}
		}
		pool = kept
	}
	if len(pool) == 0 {
		return 0, false
	}
	return pool[rng.IntN(len(pool))].id, true
}

func lowerSet(items []string) map[string]bool {
	set := make(map[string]bool, len(items))
	for _, s := range items {
		set[strings.ToLower(s)] = true
	}
	return set
}
