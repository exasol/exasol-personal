// Copyright 2026 Exasol AG
// SPDX-License-Identifier: MIT

package presets

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/exasol/exasol-personal/internal/resource"
)

var (
	ErrDependencyCycle        = errors.New("dependency cycle")
	ErrDependencyNotDirectory = errors.New("dependency is not a directory")
)

// Member is one preset of a deployment, selected by the user or declared as a
// dependency by another member.
type Member struct {
	Name     string
	Dir      string
	Manifest *Manifest
}

// WithDefaults completes a preset selected alone with its default presets.
// Several selected presets already name the whole deployment.
func WithDefaults(
	selected []Member, resolve func(name string) (Member, error),
) ([]Member, error) {
	if len(selected) != 1 {
		return selected, nil
	}

	members := slices.Clone(selected)
	for _, name := range selected[0].Manifest.Defaults {
		member, err := resolve(name)
		if err != nil {
			return nil, fmt.Errorf(
				"default preset %q of preset %q: %w",
				name,
				selected[0].Name,
				err,
			)
		}
		members = append(members, member)
	}

	return members, nil
}

// ExpandDependencies inserts every dependency before the preset that declares
// it. A dependency keeps the first position it appears at.
func ExpandDependencies(ctx context.Context, selected []Member) ([]Member, error) {
	names := make([]string, len(selected))
	for index, member := range selected {
		names[index] = member.Name
	}
	if err := CheckUniqueNames(names); err != nil {
		return nil, err
	}

	expansion := &dependencyExpansion{added: map[string]bool{}}
	for _, member := range selected {
		if expansion.added[member.Name] {
			return nil, fmt.Errorf(
				"%w %q: a selected preset has the name of a dependency",
				ErrDuplicatePresetName, member.Name,
			)
		}
		if err := expansion.visit(ctx, member); err != nil {
			return nil, err
		}
	}

	return expansion.ordered, nil
}

type dependencyExpansion struct {
	ordered []Member
	added   map[string]bool
	path    []string
}

func (e *dependencyExpansion) visit(ctx context.Context, member Member) error {
	if slices.Contains(e.path, member.Name) {
		return fmt.Errorf("%w: %s -> %s",
			ErrDependencyCycle, strings.Join(e.path, " -> "), member.Name)
	}
	if e.added[member.Name] {
		return nil
	}

	e.path = append(e.path, member.Name)
	for _, name := range member.Manifest.Dependencies {
		dependency, err := resolveDependency(ctx, member, name)
		if err != nil {
			return err
		}
		if err := e.visit(ctx, dependency); err != nil {
			return err
		}
	}
	e.path = e.path[:len(e.path)-1]

	e.added[member.Name] = true
	e.ordered = append(e.ordered, member)

	return nil
}

// resolveDependency resolves a dependency through the resources of the preset
// that declares it.
func resolveDependency(ctx context.Context, dependent Member, name string) (Member, error) {
	if err := ValidateName(name); err != nil {
		return Member{}, fmt.Errorf("dependency of preset %q: %w", dependent.Name, err)
	}

	layered, err := LayerContext(ctx, dependent.Dir, dependent.Name)
	if err != nil {
		return Member{}, err
	}
	dir, err := resource.FromContext(layered).Resolve(layered, name)
	if err != nil {
		return Member{}, fmt.Errorf("dependency %q of preset %q: %w", name, dependent.Name, err)
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return Member{}, fmt.Errorf(
			"%w: dependency %q of preset %q resolves to %s",
			ErrDependencyNotDirectory, name, dependent.Name, dir,
		)
	}
	manifest, err := ReadManifest(dir)
	if err != nil {
		return Member{}, err
	}

	return Member{Name: name, Dir: dir, Manifest: manifest}, nil
}
