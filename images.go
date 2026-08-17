package main

import (
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
)

// cmdImages is the non-interactive counterpart of the TUI: every image with
// the evidence explaining why it is (or is not) referenced.
func cmdImages(args []string) error {
	var jsonOut bool
	for _, a := range args {
		switch a {
		case "--json":
			jsonOut = true
		default:
			return usageErrorf("images: unknown flag %q", a)
		}
	}
	ctx, err := currentContext()
	if err != nil {
		return err
	}
	store, err := loadStore()
	if err != nil {
		return err
	}
	rows, err := analyzeImages(store, ctx)
	if err != nil {
		return err
	}
	if jsonOut {
		return printJSON(jsonImagesOut{
			SchemaVersion: jsonSchemaVersion,
			Context:       ctx,
			Images:        toJSONImages(rows),
		})
	}

	orphans := 0
	for _, st := range rows {
		if st.Orphan() {
			orphans++
		}
	}
	fmt.Printf("Images in context %q — %d total, %d orphan:\n\n", ctx, len(rows), orphans)
	w := tabwriter.NewWriter(os.Stdout, 2, 4, 2, ' ', 0)
	fmt.Fprintln(w, "IMAGE ID\tREPOSITORY:TAG\tSIZE\tLAST REF\tSTATUS\tREFERENCED BY")
	for _, st := range rows {
		lastRef := "-"
		if t := st.LastReferenced(); !t.IsZero() {
			lastRef = t.Local().Format("2006-01-02")
		}
		status := fmt.Sprintf("refs:%d", len(st.Evidence))
		switch {
		case st.InUse:
			status = "in-use"
		case st.Pinned:
			status = "pinned"
		case st.Orphan():
			status = "ORPHAN"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n",
			shortID(st.Image.ID), st.Image.ref(), st.Image.Size,
			lastRef, status, evidenceSummary(st))
	}
	w.Flush()
	return nil
}

// evidenceSummary renders the first reference reason plus a count of the rest.
func evidenceSummary(st *imageStatus) string {
	if len(st.Evidence) == 0 {
		return "-"
	}
	s := st.Evidence[0].Detail
	if rest := len(st.Evidence) - 1; rest > 0 {
		s += fmt.Sprintf(" (+%d more)", rest)
	}
	return strings.ReplaceAll(s, "\t", " ")
}
