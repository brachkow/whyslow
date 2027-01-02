// Package projects finds the project a working directory belongs to.
package projects

import (
	"os"
	"path/filepath"
)

var projectMarkers = []string{".git", "package.json", "pyproject.toml", "Cargo.toml", "go.mod", "Gemfile", "deno.json"}

func hasMarker(directory string, markers []string) bool {
	for _, marker := range markers {
		if _, err := os.Stat(filepath.Join(directory, marker)); err == nil {
			return true
		}
	}
	return false
}

func findUp(start, home string, markers []string) string {
	// Home itself is never a project, even when it is a dotfiles repo
	for directory := start; directory != home && directory != filepath.Dir(directory); directory = filepath.Dir(directory) {
		if hasMarker(directory, markers) {
			return directory
		}
	}
	return ""
}

// FindRoot returns "" for a directory outside any project.
// Repository root wins over nested package manifests, so a monorepo stays one project
func FindRoot(cwd, home string) string {
	if root := findUp(cwd, home, []string{".git"}); root != "" {
		return root
	}
	return findUp(cwd, home, projectMarkers)
}

// ReadRoots maps each working directory that lies in a project to that project's root
func ReadRoots(cwds map[int]string, home string) map[string]string {
	roots := map[string]string{}
	checked := map[string]bool{}
	for _, cwd := range cwds {
		if checked[cwd] {
			continue
		}
		checked[cwd] = true
		if root := FindRoot(cwd, home); root != "" {
			roots[cwd] = root
		}
	}
	return roots
}
