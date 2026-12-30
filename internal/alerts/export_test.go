package alerts

import "github.com/igeargeek/sales-system-api/internal/models"

// HasChecker lets the external tests (testutil imports the handlers, which
// import this package) see that every entity type is covered.
func HasChecker(t models.NotificationEntityType) bool { return checkers[t] != nil }
