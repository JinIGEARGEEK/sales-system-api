package handlers

import (
	"fmt"
	"unicode/utf8"

	"github.com/gofiber/fiber/v2"

	"github.com/igeargeek/sales-system-api/internal/utils"
)

// optionalText trims an optional free-text value (blank = nil) and caps it
// at maxLen runes. A longer value writes a 422 {key: too_long} and returns
// utils.ErrHandled — the caller should `return nil`.
func optionalText(c *fiber.Ctx, key string, v *string, maxLen int) (*string, error) {
	trimmed := trimmedOptional(v)
	if trimmed != nil && utf8.RuneCountInString(*trimmed) > maxLen {
		_ = utils.ValidationError(c, fmt.Sprintf("%s is at most %d characters", key, maxLen), map[string][]string{key: {"too_long"}})
		return nil, utils.ErrHandled
	}
	return trimmed, nil
}
