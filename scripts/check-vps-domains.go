package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/Aftab700/knock/internal/zones"
)

func validateDomains(apexes, dashboard string) error {
	for _, domain := range strings.Split(apexes, ",") {
		if err := zones.ValidateApex(domain, false); err != nil {
			return fmt.Errorf("invalid apex domain %q: %w", domain, err)
		}
	}
	if err := zones.ValidateDomain(dashboard, false); err != nil {
		return fmt.Errorf("invalid dashboard domain %q: %w", dashboard, err)
	}
	return nil
}

func main() {
	if err := validateDomains(os.Getenv("KNOCK_DOMAINS"), os.Getenv("KNOCK_DASHBOARD_DOMAIN")); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
