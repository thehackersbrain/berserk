package docker

import (
	"strings"
)

// Search returns all containers whose name contains term (case-insensitive).
func Search(containers []Container, term string) []Container {
	lower := strings.ToLower(term)
	var results []Container

	for _, c := range containers {
		if strings.Contains(strings.ToLower(c.Name), lower) {
			results = append(results, c)
		}
	}

	return results
}

// SearchByCategory returns all containers tagged with category term
// (exact, case-insensitive), matching how tools are filtered by category.
func SearchByCategory(containers []Container, term string) []Container {
	term = strings.TrimSpace(term)
	var results []Container

	for _, c := range containers {
		for _, cat := range c.Category {
			if strings.EqualFold(cat, term) {
				results = append(results, c)
				break
			}
		}
	}

	return results
}
