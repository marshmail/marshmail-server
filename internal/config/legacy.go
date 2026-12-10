package config

import (
	"fmt"
	"slices"
	"strings"

	"github.com/caarlos0/env/v11"
)

// MigrationGuideURL explains the move from Silopost, the former name of
// Marshmail, including the renamed environment variables.
const MigrationGuideURL = "https://github.com/marshmail/marshmail/blob/main/docs/migrating-from-silopost.md"

// legacyEnvPrefix is the prefix the variables had under the former name
// Silopost; it is still checked so that an instance upgraded without renaming
// them refuses to start instead of running on defaults.
const legacyEnvPrefix = "SILO_"

const envPrefix = "MARSHMAIL_"

// checkLegacyEnv fails when environ (os.Environ form) sets an old SILO_<X>
// variable whose MARSHMAIL_<X> is a known setting and is not set.
func checkLegacyEnv(environ []string) error {
	params, err := env.GetFieldParams(&Config{})
	if err != nil {
		return fmt.Errorf("config: list variables: %w", err)
	}
	known := make(map[string]bool, len(params))
	for _, p := range params {
		known[p.Key] = true
	}
	set := make(map[string]bool, len(environ))
	for _, kv := range environ {
		k, _, _ := strings.Cut(kv, "=")
		set[k] = true
	}
	var found []string
	for k := range set {
		rest, ok := strings.CutPrefix(k, legacyEnvPrefix)
		if ok && known[envPrefix+rest] && !set[envPrefix+rest] {
			found = append(found, k)
		}
	}
	if len(found) == 0 {
		return nil
	}
	slices.Sort(found)
	return fmt.Errorf("found settings of Silopost, the former name of Marshmail: %s; rename each %s* variable to %s* "+
		"(for example %s to %s%s), see %s",
		strings.Join(found, ", "), legacyEnvPrefix, envPrefix, found[0], envPrefix, strings.TrimPrefix(found[0], legacyEnvPrefix),
		MigrationGuideURL)
}
