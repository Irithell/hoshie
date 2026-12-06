// Package engine implements the game rules of hoshie on top of internal/store.
package engine

import "math"

// rarityBase is the lumas base value per rarity. Unknown rarities count 0, as in
// the original calculateLumas; the max(10, ...) floor still applies.
var rarityBase = map[string]int64{
	"Mythic":    500,
	"Legendary": 350,
	"Epic":      150,
	"Rare":      50,
	"Common":    10,
}

// Lumas returns a character's value: max(10, base + floor(favourites × 0.1) +
// botLikes × 10), raised by 5/15/30/50% for 1/3/6/10+ keys. The arithmetic follows
// the original JavaScript (float64 products, then floor) so values match exactly.
func Lumas(rarity string, favourites, botLikes, keys int64) int64 {
	value := max(10, rarityBase[rarity]+int64(math.Floor(float64(favourites)*0.1))+botLikes*10)
	switch {
	case keys >= 10:
		value = int64(math.Floor(float64(value) * 1.5))
	case keys >= 6:
		value = int64(math.Floor(float64(value) * 1.3))
	case keys >= 3:
		value = int64(math.Floor(float64(value) * 1.15))
	case keys >= 1:
		value = int64(math.Floor(float64(value) * 1.05))
	}
	return value
}
