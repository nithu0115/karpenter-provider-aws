/*
Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

// nitro_sandbox_gen scrapes the "Supported instance types" tables of the Amazon EC2 User Guide page for
// Nitro Sandboxes and writes them as a Go map. Each row of those tables is either
// "All instance types, except: a | b" or an explicit list of instance types.
//
// Usage: go run hack/code/nitro_sandbox_gen/main.go --output pkg/providers/instancetype/offering/zz_generated.nitro_sandbox.go
package main

import (
	"flag"
	"fmt"
	"go/format"
	"log"
	"net/http"
	"os"
	"sort"
	"strings"

	"github.com/PuerkitoBio/goquery"
	"github.com/samber/lo"
)

const defaultURL = "https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/amazon-ec2-nitro-sandboxes.html"

const fileFormat = `
%s
package offering

// GENERATED FILE. DO NOT EDIT DIRECTLY.
// Update hack/code/nitro_sandbox_gen/main.go and re-generate to edit.
// Source: %s

// NitroSandboxFamilies lists the instance families that support Nitro Sandboxes, keyed by lowercase family.
// When All is true, every size of the family is supported except those in Types. When All is false, only
// the sizes in Types are supported.
var NitroSandboxFamilies = map[string]NitroSandboxFamilySupport{
%s}
`

type family struct {
	all   bool
	types []string
}

func main() {
	url := flag.String("url", defaultURL, "EC2 User Guide page for Nitro Sandboxes")
	output := flag.String("output", "", "file to write")
	flag.Parse()
	if *output == "" {
		log.Fatalf("Usage: nitro_sandbox_gen --output pkg/providers/instancetype/offering/zz_generated.nitro_sandbox.go")
	}

	response := lo.Must(http.Get(*url))
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		log.Fatalf("GET %s: %s", *url, response.Status)
	}
	doc := lo.Must(goquery.NewDocumentFromReader(response.Body))

	families := map[string]family{}
	doc.Find("table").Each(func(_ int, table *goquery.Selection) {
		if !strings.HasSuffix(strings.TrimSpace(table.Find("caption").Text()), "support Nitro Sandboxes") {
			return
		}
		table.Find("tr").Each(func(_ int, row *goquery.Selection) {
			cells := row.Find("td")
			if cells.Length() != 2 {
				return
			}
			name := strings.ToLower(strings.TrimSpace(cells.Eq(0).Text()))
			text := strings.TrimSpace(cells.Eq(1).Text())
			types := cells.Eq(1).Find("code").Map(func(_ int, c *goquery.Selection) string {
				return strings.TrimSpace(c.Text())
			})
			sort.Strings(types)
			switch {
			case strings.HasPrefix(text, "All instance types"):
				families[name] = family{all: true, types: types}
			case len(types) > 0:
				families[name] = family{all: false, types: types}
			default:
				log.Fatalf("family %q: unrecognized cell %q", name, text)
			}
		})
	})
	// A layout change on the page would otherwise silently produce an empty map and disable sandboxes.
	if len(families) < 50 {
		log.Fatalf("parsed only %d families from %s; the page layout may have changed", len(families), *url)
	}

	names := lo.Keys(families)
	sort.Strings(names)
	var body strings.Builder
	for _, name := range names {
		f := families[name]
		quoted := lo.Map(f.types, func(t string, _ int) string { return fmt.Sprintf("%q", t) })
		fmt.Fprintf(&body, "\t%q: {All: %t, Types: []string{%s}},\n", name, f.all, strings.Join(quoted, ", "))
	}

	license := lo.Must(os.ReadFile("hack/boilerplate.go.txt"))
	formatted := lo.Must(format.Source(fmt.Appendf(nil, fileFormat, license, *url, body.String())))
	lo.Must0(os.WriteFile(*output, formatted, 0o644))
	log.Printf("wrote %d families to %s", len(families), *output)
}
