package discord

import (
	"fmt"
	"slices"
	"strings"
)

// Each name has a garmin_skills/support_<name>.md file and an entry in the load_support_guide schema.
var garminSupportGuides = []string{"settings", "login", "playlists", "playback", "rpc", "scrobbling", "discovery", "casting"}

func loadGarminSupportAnswerSkill() (string, error) {
	data, err := garminSkillFiles.ReadFile("garmin_skills/support.md")
	if err != nil {
		return "", fmt.Errorf("loading support skill: %w", err)
	}
	project, err := loadGarminProjectReference()
	if err != nil {
		return "", err
	}
	return string(data) + "\n\nVerified project reference:\n" + project, nil
}

func loadGarminSupportGuide(name string) (string, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	if !slices.Contains(garminSupportGuides, name) {
		return "", fmt.Errorf("unknown support guide %q; available guides: %s", name, strings.Join(garminSupportGuides, ", "))
	}
	data, err := garminSkillFiles.ReadFile("garmin_skills/support_" + name + ".md")
	if err != nil {
		return "", fmt.Errorf("loading support guide %s: %w", name, err)
	}
	return string(data), nil
}

func loadGarminProjectReference() (string, error) {
	project, err := loadGarminSkill("metrolist")
	if err != nil {
		return "", err
	}
	core, _, _ := strings.Cut(project, "\n## On-demand platform and feature details")
	return strings.TrimSpace(core), nil
}
