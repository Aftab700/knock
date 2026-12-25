// Generate the dashboard timezone catalog from the Go toolchain's IANA data.
// Run from the repository root: go run ./scripts/generate-timezones
package main

import (
	"archive/zip"
	"bufio"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

type zone struct {
	Value   string   `json:"value"`
	Aliases []string `json:"aliases"`
	Periods []period `json:"periods"`
}

type period struct {
	Start        int64  `json:"start"`
	Offset       int    `json:"offset"`
	Abbreviation string `json:"abbreviation"`
}

//go:embed links.txt
var linkData string

func aliasTargets(data string) (map[string]string, error) {
	links := make(map[string]string)
	scanner := bufio.NewScanner(strings.NewReader(data))
	for scanner.Scan() {
		line := strings.TrimSpace(strings.SplitN(scanner.Text(), "#", 2)[0])
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 2 {
			return nil, fmt.Errorf("invalid alias link: %q", line)
		}
		links[fields[1]] = fields[0]
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	for alias, target := range links {
		seen := map[string]bool{alias: true}
		for links[target] != "" {
			if seen[target] {
				return nil, fmt.Errorf("alias cycle at %s", target)
			}
			seen[target] = true
			target = links[target]
		}
		links[alias] = target
	}
	return links, nil
}

func zonePeriods(location *time.Location, year int) []period {
	end := time.Date(year+1, time.January, 1, 0, 0, 0, 0, time.UTC)
	instant := time.Date(year, time.January, 1, 0, 0, 0, 0, time.UTC)
	periods := make([]period, 0, 3)
	for instant.Before(end) {
		local := instant.In(location)
		name, offset := local.Zone()
		periods = append(periods, period{Start: instant.Unix(), Offset: offset, Abbreviation: name})
		_, next := local.ZoneBounds()
		if next.IsZero() || !next.After(instant) {
			break
		}
		instant = next
	}
	return periods
}

func generate() error {
	links, err := aliasTargets(linkData)
	if err != nil {
		return err
	}
	archive, err := zip.OpenReader(filepath.Join(runtime.GOROOT(), "lib", "time", "zoneinfo.zip"))
	if err != nil {
		return err
	}
	defer archive.Close()
	year := time.Now().UTC().Year()
	zones := make([]zone, 0, len(archive.File))
	for _, file := range archive.File {
		if file.FileInfo().IsDir() || file.Name == "Local" || links[file.Name] != "" {
			continue
		}
		reader, err := file.Open()
		if err != nil {
			return err
		}
		data, err := io.ReadAll(reader)
		closeErr := reader.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
		location, err := time.LoadLocationFromTZData(file.Name, data)
		if err != nil {
			return fmt.Errorf("load %s: %w", file.Name, err)
		}
		aliases := make([]string, 0)
		for alias, target := range links {
			if target == file.Name {
				aliases = append(aliases, alias)
			}
		}
		slices.Sort(aliases)
		zones = append(zones, zone{Value: file.Name, Aliases: aliases, Periods: zonePeriods(location, year)})
	}
	for alias, target := range links {
		if !slices.ContainsFunc(zones, func(zone zone) bool { return zone.Value == target }) {
			return fmt.Errorf("alias %s targets missing zone %s", alias, target)
		}
	}
	slices.SortFunc(zones, func(a, b zone) int {
		if a.Value < b.Value {
			return -1
		}
		if a.Value > b.Value {
			return 1
		}
		return 0
	})
	data, err := json.MarshalIndent(struct {
		Year  int    `json:"year"`
		Zones []zone `json:"zones"`
	}{year, zones}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile("ui/src/timeZones.json", append(data, '\n'), 0644)
}

func main() {
	if err := generate(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
