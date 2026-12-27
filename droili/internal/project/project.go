package project

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"text/template"
)

type Config struct {
	Name        string `json:"name"`
	PackageName string `json:"packageName"`
	PackagePath string `json:"-"`
}

var (
	projectNamePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]*$`)
	packagePartPattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
)

func ValidateProjectName(name string) error {
	if !projectNamePattern.MatchString(name) {
		return fmt.Errorf("invalid project name %q: use letters, numbers, _ or -, and start with a letter", name)
	}
	return nil
}

func ValidatePackageName(name string) error {
	parts := strings.Split(name, ".")
	if len(parts) < 2 {
		return errors.New("package name must contain at least two dot-separated parts")
	}
	for _, part := range parts {
		if !packagePartPattern.MatchString(part) {
			return fmt.Errorf("invalid package name %q: each part must start with a lowercase letter and contain lowercase letters, numbers or underscores", name)
		}
	}
	return nil
}

func CheckDestination(dest string, force bool) error {
	info, err := os.Stat(dest)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("destination exists and is not a directory: %s", dest)
	}
	entries, err := os.ReadDir(dest)
	if err != nil {
		return err
	}
	if len(entries) > 0 && !force {
		return fmt.Errorf("destination directory is not empty: %s (use --force to write into it)", dest)
	}
	return nil
}

func Generate(source fs.FS, destination string, cfg Config) error {
	if err := os.MkdirAll(destination, 0o755); err != nil {
		return err
	}

	return fs.WalkDir(source, ".", func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == "." || entry.IsDir() {
			return nil
		}

		// The package directory is renamed to match the supplied application ID.
		relative := path
		if strings.HasPrefix(relative, "app/src/main/java/com/example/app/") {
			relative = strings.Replace(relative,
				"app/src/main/java/com/example/app/",
				"app/src/main/java/"+cfg.PackagePath+"/", 1)
		}

		target := filepath.Join(destination, filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}

		content, err := fs.ReadFile(source, path)
		if err != nil {
			return err
		}

		out, err := os.Create(target)
		if err != nil {
			return err
		}

		tmpl, err := template.New(path).Option("missingkey=error").Parse(string(content))
		if err == nil {
			err = tmpl.Execute(out, cfg)
		}
		closeErr := out.Close()
		if err != nil {
			return fmt.Errorf("render %s: %w", path, err)
		}
		if closeErr != nil {
			return closeErr
		}
		return nil
	})
}

func ReadConfig(path string) (Config, error) {
	var cfg Config
	data, err := os.ReadFile(path)
	if err != nil {
		return cfg, err
	}
	err = json.Unmarshal(data, &cfg)
	return cfg, err
}
