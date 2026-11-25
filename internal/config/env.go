package config

import "os"

// EnvPrefix is the prefix of the environment variables the CLI reads.
const EnvPrefix = "OSTRA_"

// LookupEnv returns the value of OSTRA_<name>. An unset or empty variable
// returns "" and false.
func LookupEnv(name string) (string, bool) {
	if v := os.Getenv(EnvPrefix + name); v != "" {
		return v, true
	}
	return "", false
}

// Getenv is LookupEnv without the presence flag.
func Getenv(name string) string {
	v, _ := LookupEnv(name)
	return v
}
