// Command connector-views prints the manifest of this build's Digi views (internal/digiviews): the DIGI_VIEWS.json
// asset the release workflow publishes and lists in SHA256SUMS. Never released itself.
//
//	connector-views                 print it
//	connector-views -against FILE   compare it with an earlier one: exit 1 when a read written for that one would break
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/digitrade-e/digi-erp-connector/internal/digiviews"
)

func main() {
	against := flag.String("against", "", "an earlier manifest")
	flag.Parse()
	if err := run(*against, flag.NArg()); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(against string, extra int) error {
	if extra > 0 {
		return errors.New("usage: connector-views [-against FILE]")
	}
	now, err := digiviews.ParseManifest(digiviews.ManifestFile)
	if err != nil {
		return err
	}
	if against == "" {
		b, err := now.JSON()
		if err == nil {
			_, err = os.Stdout.Write(b)
		}
		return err
	}
	b, err := os.ReadFile(against)
	if err != nil {
		return err
	}
	older, err := digiviews.ParseManifest(b)
	if err != nil {
		return fmt.Errorf("%s: %w", against, err)
	}
	if breaks := now.Breaks(older); len(breaks) > 0 {
		return errors.New("the Digi views may only grow:\n  " + strings.Join(breaks, "\n  "))
	}
	fmt.Printf("views %s over %s: nothing lost\n", now.Version, older.Version)
	return nil
}
