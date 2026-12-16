package methods

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"go.livingit.de/reuse/flag"
)

// Commands runs the verbs of a binary with reuse/flag; Program names the binary in messages
type Commands struct {
	Program string
	Verbs   []string
}

// Operands returns the verbs after the n verbs of the command, which must be exactly names; RunVerbs ignores them
func (c Commands) Operands(n int, names ...string) ([]string, error) {
	if rest := c.Verbs[n:]; len(rest) == len(names) {
		return rest, nil
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("%s: unexpected arguments %q", strings.Join(c.Verbs[:n], " "), c.Verbs[n:])
	}
	return nil, fmt.Errorf("usage: %s %s <%s>", c.Program, strings.Join(c.Verbs[:n], " "), strings.Join(names, "> <"))
}

// Without returns a runner for a command of n verbs that takes no operands
func (c Commands) Without(n int, fn func() error) func(context.Context) error {
	return func(context.Context) error {
		if _, err := c.Operands(n); err != nil {
			return err
		}
		return fn()
	}
}

// Run dispatches the verbs; an unknown verb gets suggestions and a pointer to help
func (c Commands) Run(table map[string]any) error {
	err := flag.RunVerbs(context.Background(), table, c.Verbs)
	var unknown *flag.UnknownVerbError
	switch {
	case errors.As(err, &unknown) && len(unknown.Suggestions) > 0:
		return fmt.Errorf("%w; did you mean %s? (%s help)", err, strings.Join(unknown.Suggestions, ", "), c.Program)
	case errors.Is(err, flag.ErrUnknownVerb), errors.Is(err, flag.ErrNoDefaultRunner), errors.Is(err, flag.ErrNothingToRun):
		return fmt.Errorf("%w (%s help)", err, c.Program)
	}
	return err
}
