package app

import (
	"github.com/spf13/viper"
	"testing"
)

func TestSkipMigrateStartupConfiguration(t *testing.T) {
	old := viper.Get("SKIP_DB_MIGRATE")
	t.Cleanup(func() { viper.Set("SKIP_DB_MIGRATE", old) })
	for _, tc := range []struct {
		env, file string
		want      bool
	}{
		{"", "", false}, {"", "true", true}, {"false", "true", false},
		{" TRUE ", "false", true}, {"1", "", true}, {"yes", "", true}, {"no", "", false},
	} {
		t.Run(tc.env+"/"+tc.file, func(t *testing.T) {
			t.Setenv("SKIP_DB_MIGRATE", tc.env)
			viper.Set("SKIP_DB_MIGRATE", tc.file)
			if got := skipMigrateAtStartup(); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}
