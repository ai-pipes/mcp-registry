package domain

var skillSpec = KindSpec{
	Kind:       KindSkill,
	EntryFile:  "SKILL.md",
	ExtraFiles: true,
	OverMCP:    true,
	Parse:      parseSkill,
}

// parseSkill checks name and description and keeps the whole frontmatter in Fields.
func parseSkill(data map[string]any) (Parsed, error) {
	name, description, err := ParseNameAndDescription(data)
	if err != nil {
		return Parsed{}, err
	}
	return Parsed{Name: name, Description: description, Fields: data}, nil
}
