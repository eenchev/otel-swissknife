package contract

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
)

// writeMarkdown writes a summary for a pull request comment or the
// GitHub job summary: a table per contract and the problems of the rules
// that fail.
func writeMarkdown(w io.Writer, results []Result) error {
	var b strings.Builder
	for _, r := range results {
		mark := "✅"
		if !r.Passed {
			mark = "❌"
		}
		fmt.Fprintf(&b, "### %s Contract `%s`\n\n", mark, r.Contract)
		fmt.Fprintf(&b, "%s, %s, %s.\n\n", plural(r.Errors, "error"), plural(r.Warnings, "warning"), plural(r.Items, "item"))
		b.WriteString("| Status | Rule | Signal | Severity | Result |\n|---|---|---|---|---|\n")
		for _, rr := range r.Rules {
			fmt.Fprintf(&b, "| %s | %s | %s | %s | %s |\n", statusMark(rr), mdCell(rr.Name), rr.Signal, rr.Severity,
				mdCell(summary(rr)+knownText(rr)))
		}
		b.WriteString("\n")
		for _, rr := range r.Rules {
			if len(rr.Problems) == 0 {
				continue
			}
			fmt.Fprintf(&b, "<details><summary>%s: %s</summary>\n\n", mdCell(rr.Name), plural(len(rr.Problems), "problem"))
			for _, p := range rr.Problems {
				fmt.Fprintf(&b, "- `%s`\n", strings.ReplaceAll(p.Line(), "`", "'"))
			}
			b.WriteString("\n</details>\n\n")
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func statusMark(rr RuleResult) string {
	switch {
	case rr.Status == StatusPass:
		return "✅ pass"
	case rr.Status == StatusSkip:
		return "⏭️ skip"
	case rr.Severity == SevError:
		return "❌ fail"
	}
	return "⚠️ warn"
}

func knownText(rr RuleResult) string {
	if rr.Known == 0 {
		return ""
	}
	return fmt.Sprintf(" (%s in the baseline)", plural(rr.Known, "known violation"))
}

// mdCell escapes the text for a Markdown table cell.
func mdCell(s string) string {
	s = strings.ReplaceAll(s, "|", `\|`)
	return strings.ReplaceAll(s, "\n", " ")
}

// SARIF 2.1.0, the format of GitHub code scanning.
type sarifLog struct {
	Schema  string     `json:"$schema"`
	Version string     `json:"version"`
	Runs    []sarifRun `json:"runs"`
}

type sarifRun struct {
	Tool    sarifTool     `json:"tool"`
	Results []sarifResult `json:"results"`
}

type sarifTool struct {
	Driver sarifDriver `json:"driver"`
}

type sarifDriver struct {
	Name           string      `json:"name"`
	InformationURI string      `json:"informationUri"`
	Rules          []sarifRule `json:"rules"`
}

type sarifRule struct {
	ID               string    `json:"id"`
	ShortDescription sarifText `json:"shortDescription"`
}

type sarifText struct {
	Text string `json:"text"`
}

type sarifResult struct {
	RuleID    string          `json:"ruleId"`
	Level     string          `json:"level"`
	Message   sarifText       `json:"message"`
	Locations []sarifLocation `json:"locations"`
}

type sarifLocation struct {
	Physical sarifPhysical `json:"physicalLocation"`
}

type sarifPhysical struct {
	Artifact sarifArtifact `json:"artifactLocation"`
	Region   sarifRegion   `json:"region"`
}

type sarifArtifact struct {
	URI string `json:"uri"`
}

type sarifRegion struct {
	StartLine int `json:"startLine"`
}

// writeSARIF writes SARIF for GitHub code scanning: a SARIF rule per
// contract rule and a result per problem. The location is the line of the
// rule in the contract file, because the telemetry has no source line.
func writeSARIF(w io.Writer, results []Result) error {
	run := sarifRun{
		Tool: sarifTool{Driver: sarifDriver{
			Name:           "otel-swissknife contract",
			InformationURI: "https://github.com/eenchev/otel-swissknife/blob/main/docs/contracts.md",
			Rules:          []sarifRule{},
		}},
		Results: []sarifResult{},
	}
	for _, r := range results {
		lines := ruleLines(r.File)
		for _, rr := range r.Rules {
			id := r.Contract + "/" + rr.Name
			run.Tool.Driver.Rules = append(run.Tool.Driver.Rules, sarifRule{ID: id, ShortDescription: sarifText{rr.Name}})
			level := "warning"
			if rr.Severity == SevError {
				level = "error"
			}
			loc := sarifLocation{Physical: sarifPhysical{
				Artifact: sarifArtifact{URI: sarifURI(r)}, Region: sarifRegion{StartLine: max(lines[rr.Name], 1)},
			}}
			for _, p := range rr.Problems {
				run.Results = append(run.Results, sarifResult{
					RuleID: id, Level: level, Message: sarifText{p.Line()}, Locations: []sarifLocation{loc},
				})
			}
		}
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(sarifLog{
		Schema:  "https://json.schemastore.org/sarif-2.1.0.json",
		Version: "2.1.0",
		Runs:    []sarifRun{run},
	})
}

func sarifURI(r Result) string {
	if r.File == "" {
		return r.Contract
	}
	return strings.TrimPrefix(strings.ReplaceAll(r.File, `\`, "/"), "./")
}

// ruleLines finds the line of each rule name in a contract file. It reads
// "name: X" lines; a rule that it does not find gets line 1.
func ruleLines(path string) map[string]int {
	out := map[string]int{}
	data, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	for i, line := range bytes.Split(data, []byte("\n")) {
		s := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(string(line)), "-"))
		name, ok := strings.CutPrefix(s, "name:")
		if !ok {
			continue
		}
		name = strings.Trim(strings.TrimSpace(name), `"'`)
		if _, seen := out[name]; !seen {
			out[name] = i + 1
		}
	}
	return out
}
