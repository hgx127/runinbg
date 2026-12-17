package app

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"
)

type jobConfig struct {
	program string
	args    []string
	cwd     string
	stdout  string
	stderr  string
	env     envValues
	path    string
}

func readJobConfig(path string) (jobConfig, error) {
	var config jobConfig
	absolute, err := filepath.Abs(path)
	if err != nil {
		return config, fmt.Errorf("resolve config path: %w", err)
	}
	file, err := os.Open(absolute)
	if err != nil {
		return config, fmt.Errorf("open config %q: %w", absolute, err)
	}
	defer file.Close()

	decoder := yaml.NewDecoder(file)
	var document yaml.Node
	if err := decoder.Decode(&document); err != nil {
		return config, fmt.Errorf("read config %q: %w", absolute, err)
	}
	var extra yaml.Node
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err != nil {
			return config, fmt.Errorf("read config %q: %w", absolute, err)
		}
		return config, fmt.Errorf("config %q must contain exactly one YAML document", absolute)
	}
	if len(document.Content) != 1 || document.Content[0].Kind != yaml.MappingNode {
		return config, fmt.Errorf("config %q must be a YAML mapping", absolute)
	}
	root := document.Content[0]
	seen := make(map[string]bool)
	for i := 0; i < len(root.Content); i += 2 {
		key, value := root.Content[i], root.Content[i+1]
		if key.Kind != yaml.ScalarNode || key.Tag != "!!str" {
			return config, fmt.Errorf("config %q: field names must be strings", absolute)
		}
		if seen[key.Value] {
			return config, fmt.Errorf("config %q: duplicate field %q", absolute, key.Value)
		}
		seen[key.Value] = true
		switch key.Value {
		case "program", "cwd", "stdout", "stderr":
			text, err := configString(value)
			if err != nil {
				return config, fmt.Errorf("config %q field %s: %w", absolute, key.Value, err)
			}
			switch key.Value {
			case "program":
				config.program = text
			case "cwd":
				config.cwd = text
			case "stdout":
				config.stdout = text
			case "stderr":
				config.stderr = text
			}
		case "args":
			if value.Kind != yaml.SequenceNode {
				return config, fmt.Errorf("config %q field args must be a string list", absolute)
			}
			for _, item := range value.Content {
				text, err := configString(item)
				if err != nil {
					return config, fmt.Errorf("config %q field args: %w", absolute, err)
				}
				config.args = append(config.args, text)
			}
		case "env":
			if value.Kind != yaml.MappingNode {
				return config, fmt.Errorf("config %q field env must be a string mapping", absolute)
			}
			config.env = make(envValues)
			for j := 0; j < len(value.Content); j += 2 {
				name, nameErr := configString(value.Content[j])
				text, valueErr := configString(value.Content[j+1])
				if nameErr != nil || name == "" || strings.ContainsAny(name, "=\x00") {
					return config, fmt.Errorf("config %q has an invalid environment variable name", absolute)
				}
				if valueErr != nil {
					return config, fmt.Errorf("config %q environment variable %q: %w", absolute, name, valueErr)
				}
				for previous := range config.env {
					if strings.EqualFold(previous, name) {
						return config, fmt.Errorf("config %q has duplicate environment variable %q", absolute, name)
					}
				}
				expanded, err := expandConfigEnv(text)
				if err != nil {
					return config, fmt.Errorf("config %q environment variable %q: %w", absolute, name, err)
				}
				config.env[name] = expanded
			}
		default:
			return config, fmt.Errorf("config %q: unknown field %q", absolute, key.Value)
		}
	}
	if strings.TrimSpace(config.program) == "" {
		return config, fmt.Errorf("config %q requires a nonempty program", absolute)
	}
	config.path = absolute
	base := filepath.Dir(absolute)
	for _, field := range []*string{&config.cwd, &config.stdout, &config.stderr} {
		if *field != "" {
			*field, err = configPath(base, *field)
			if err != nil {
				return config, fmt.Errorf("config %q: %w", absolute, err)
			}
		}
	}
	if config.cwd == "" {
		config.cwd = base
	}
	if strings.ContainsAny(config.program, `\/`) || filepath.VolumeName(config.program) != "" {
		config.program, err = configPath(base, config.program)
		if err != nil {
			return config, fmt.Errorf("config %q program: %w", absolute, err)
		}
	}
	return config, nil
}

func configString(node *yaml.Node) (string, error) {
	if node.Kind != yaml.ScalarNode || node.Tag != "!!str" {
		return "", errors.New("must be a string")
	}
	if strings.ContainsRune(node.Value, 0) {
		return "", errors.New("cannot contain a NUL character")
	}
	return node.Value, nil
}

func configPath(base, path string) (string, error) {
	if filepath.IsAbs(path) {
		return filepath.Clean(path), nil
	}
	if filepath.VolumeName(path) != "" || strings.HasPrefix(path, `\`) || strings.HasPrefix(path, "/") {
		return "", fmt.Errorf("path %q must be fully absolute or relative to the config directory", path)
	}
	return filepath.Join(base, path), nil
}

func expandConfigEnv(input string) (string, error) {
	var output strings.Builder
	for i := 0; i < len(input); {
		switch {
		case strings.HasPrefix(input[i:], "{$$"):
			output.WriteString("{$")
			i += 3
		case strings.HasPrefix(input[i:], "$$"):
			output.WriteByte('$')
			i += 2
		case strings.HasPrefix(input[i:], "${"), strings.HasPrefix(input[i:], "{$"):
			end := strings.IndexByte(input[i+2:], '}')
			if end < 0 {
				return "", errors.New("unterminated environment interpolation")
			}
			expression := input[i+2 : i+2+end]
			name, fallback, hasFallback := strings.Cut(expression, ":-")
			if !validInterpolationName(name) || strings.Contains(fallback, "${") || strings.Contains(fallback, "{$") {
				return "", errors.New("invalid or nested environment interpolation")
			}
			value, exists := os.LookupEnv(name)
			if hasFallback && (!exists || value == "") {
				value = fallback
			} else if !exists {
				return "", fmt.Errorf("environment variable %q is not set", name)
			}
			output.WriteString(value)
			i += 2 + end + 1
		default:
			output.WriteByte(input[i])
			i++
		}
	}
	return output.String(), nil
}

func validInterpolationName(name string) bool {
	if name == "" {
		return false
	}
	for i, r := range name {
		if r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || i > 0 && r >= '0' && r <= '9' {
			continue
		}
		return false
	}
	return true
}
