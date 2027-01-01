package domain

// ScheduleCategoryIDs returns stable category IDs for the selected schedule type.
func ScheduleCategoryIDs(income bool) []string {
	if income {
		return []string{"salary", "advance", "freelance", "business", "housing", "scholarship", "sale", "other"}
	}
	return []string{"housing", "internet", "mobile", "utilities", "subscriptions", "sport", "credit", "education", "health", "other"}
}

func ValidScheduleCategory(id string, income bool) bool {
	for _, allowed := range ScheduleCategoryIDs(income) {
		if allowed == id {
			return true
		}
	}
	return false
}
