package rules

// Describe writes the condition of the rule as a sentence.
func (r *Rule) Describe() string { return capital(r.When.describe()) }
