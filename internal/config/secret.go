package config

import (
	"path/filepath"

	"go.yaml.in/yaml/v4"
)

// SecretRef says where a secret is. Exactly one field is set.
type SecretRef struct {
	File string
	Env  string
}

const secretRefHelp = "must say where the secret is, as { file: /path } or { env: NAME }"

// UnmarshalYAML rejects secrets written directly in the config.
func (s *SecretRef) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.AliasNode {
		node = node.Alias
	}
	if node.Kind != yaml.MappingNode {
		return safeError("a secret " + secretRefHelp + ", not the secret itself")
	}
	if len(node.Content) != 2 {
		return safeError("a secret " + secretRefHelp + ", with only one of them")
	}
	key, value := node.Content[0], node.Content[1]
	if value.Kind == yaml.AliasNode {
		value = value.Alias
	}
	if value.Kind != yaml.ScalarNode || value.Value == "" {
		return safeError("a secret " + secretRefHelp)
	}
	switch key.Value {
	case "file":
		if !filepath.IsAbs(value.Value) {
			return safeError("the file of a secret must be an absolute path")
		}
		s.File = value.Value
	case "env":
		s.Env = value.Value
	default:
		return safeError("a secret " + secretRefHelp)
	}
	return nil
}
