package cmd

import (
	"fmt"

	"github.com/MetrolistGroup/metrobot/db"
)

// CaseLogger interface for logging cases to Discord
type CaseLogger interface {
	LogCaseToDiscord(c *db.Case, targetName, moderatorName string) error
}

type CaseHandler struct {
	DB         *db.DB
	CaseLogger CaseLogger
}

// CreateCase creates a new case and optionally logs it to Discord
func (h *CaseHandler) CreateCase(platform, actionType, targetID, moderatorID, reason string) (*db.Case, error) {
	c, err := h.DB.CreateCase(platform, actionType, targetID, moderatorID, reason)
	if err != nil {
		return nil, fmt.Errorf("creating case: %w", err)
	}
	return c, nil
}
