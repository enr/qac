package qac

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func resolvePath(declared string, context planContext) (string, error) {
	bd := filepath.FromSlash(context.basedir)
	if declared == "" {
		return bd, nil
	}
	if declared == "~" || strings.HasPrefix(filepath.ToSlash(declared), "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("expanding home in path %q: %w", declared, err)
		}
		relpath := strings.TrimPrefix(declared, "~")
		return filepath.Join(home, filepath.FromSlash(relpath)), nil
	}
	dec := filepath.FromSlash(declared)
	if filepath.IsAbs(dec) {
		return dec, nil
	}
	j := filepath.Join(bd, dec)
	return filepath.Abs(j)
}
