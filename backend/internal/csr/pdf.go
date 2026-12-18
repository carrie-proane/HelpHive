package csr

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html/template"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// PDFRenderer renders a self-contained HTML report with the local Chromium browser.
// Bound concurrent print jobs to avoid spawning an unbounded number of browsers.
type PDFRenderer struct {
	slots chan struct{}
}

func NewPDFRenderer() *PDFRenderer {
	return &PDFRenderer{slots: make(chan struct{}, 2)}
}

func (r *PDFRenderer) Render(ctx context.Context, stats Stats, generatedAt time.Time) ([]byte, error) {
	select {
	case r.slots <- struct{}{}:
		defer func() { <-r.slots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	browser, err := chromiumPath()
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "helphive-csr-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	htmlPath, pdfPath := filepath.Join(dir, "report.html"), filepath.Join(dir, "report.pdf")
	var html bytes.Buffer
	view := struct {
		Stats
		GeneratedAt string
	}{stats, generatedAt.UTC().Format("2 Jan 2006, 15:04 UTC")}
	if err := reportTemplate.Execute(&html, view); err != nil {
		return nil, err
	}
	if err := os.WriteFile(htmlPath, html.Bytes(), 0600); err != nil {
		return nil, err
	}
	documentURL := (&url.URL{Scheme: "file", Path: htmlPath}).String()
	command := exec.CommandContext(ctx, browser,
		"--headless", "--no-sandbox", "--disable-dev-shm-usage",
		"--disable-gpu", "--disable-background-networking", "--no-first-run",
		"--no-default-browser-check", "--disable-extensions", "--no-pdf-header-footer",
		"--user-data-dir="+filepath.Join(dir, "profile"), "--print-to-pdf="+pdfPath,
		documentURL,
	)
	// The server can run as a numeric Docker user without a writable home.
	command.Env = append(os.Environ(), "HOME="+dir, "XDG_CONFIG_HOME="+dir, "XDG_CACHE_HOME="+dir)
	if err := command.Run(); err != nil {
		return nil, fmt.Errorf("print CSR report: %w", err)
	}
	pdf, err := os.ReadFile(pdfPath)
	if err != nil {
		return nil, err
	}
	if !bytes.HasPrefix(pdf, []byte("%PDF-")) {
		return nil, errors.New("Chromium did not produce a PDF")
	}
	return pdf, nil
}

func chromiumPath() (string, error) {
	if configured := os.Getenv("HELPHIVE_CHROME_BIN"); configured != "" {
		return exec.LookPath(configured)
	}
	for _, name := range []string{"chromium", "google-chrome", "chromium-browser"} {
		if path, err := exec.LookPath(name); err == nil {
			return path, nil
		}
	}
	return "", errors.New("Chromium is required to export CSR reports")
}

// All report text is escaped by html/template, including names and field reports.
// The page contains no scripts, external stylesheets or third-party chart assets.
var reportTemplate = template.Must(template.New("csr-report").Parse(`<!DOCTYPE html>
<html lang="en">
<head><meta charset="utf-8"><title>HelpHive CSR impact report</title>
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'">
<style>
@page { size:A4; margin:17mm 17mm 18mm; }
* { box-sizing:border-box; }
body { color:#24413b; font:11pt/1.5 "Noto Sans","DejaVu Sans",sans-serif; print-color-adjust:exact; overflow-wrap:anywhere; }
h1,h2,h3,p { margin:0; }
h1 { font-size:28pt; line-height:1.2; color:#16352d; margin:10px 0 8px; }
h2 { font-size:16pt; color:#16352d; margin:24px 0 10px; break-after:avoid; }
header { border-bottom:2px solid #168276; padding-bottom:16px; }
.brand { color:#007566; font-size:10pt; font-weight:bold; letter-spacing:1.3px; }
.muted { color:#56736b; font-size:9pt; }
.intro { margin:16px 0; }
.cards { display:grid; grid-template-columns:1fr 1fr; gap:9px; break-inside:avoid; }
.card { padding:13px 15px; border:1px solid #c9ded5; border-radius:8px; background:#f0f8f4; }
.card strong { display:block; color:#006f61; font-size:20pt; line-height:1.2; }
.card span { font-size:9pt; }
.bar-row { display:grid; grid-template-columns:76px 1fr 65px; gap:10px; align-items:center; margin:6px 0; break-inside:avoid; }
.bar { background:#e7efeb; height:12px; border-radius:3px; }
.bar div { background:#278b79; height:100%; border-radius:3px; }
table { width:100%; border-collapse:collapse; font-size:10pt; }
th { font-weight:bold; text-align:left; background:#dcece5; }
td,th { padding:8px; border-bottom:1px solid #d8e3df; vertical-align:top; }
tr { break-inside:avoid; }
.receipt { border-bottom:1px solid #d8e3df; padding:12px 0; break-inside:avoid; }
.receipt h3 { font-size:12pt; color:#16352d; }
.receipt p { margin-top:4px; }
.notes { background:#f1f6f3; border-radius:6px; margin-top:16px; padding:12px; }
.metric-value { font-weight:bold; color:#006f61; white-space:nowrap; }
</style></head>
<body>
<header>
  <div class="brand">HELPHIVE / CORPORATE SOCIAL RESPONSIBILITY</div>
  <h1>{{.Company.Name}}<br>Impact report</h1>
  <p class="muted">Generated {{.GeneratedAt}}</p>
  {{if or .Filters.StartDate .Filters.EndDate}}<p class="muted">Reporting range {{if .Filters.StartDate}}{{.Filters.StartDate}}{{else}}All earlier dates{{end}} to {{if .Filters.EndDate}}{{.Filters.EndDate}}{{else}}Latest data{{end}}</p>{{end}}
</header>
<p class="intro">{{.Narrative}}</p>
<div class="cards">
  <div class="card"><strong>{{printf "%.1f" .Totals.VolunteerHours}}</strong><span>Volunteer hours</span></div>
  <div class="card"><strong>{{.Totals.TasksFunded}}</strong><span>Funded tasks completed</span></div>
  <div class="card"><strong>{{.Totals.PeopleServed}}</strong><span>People reached (estimate)</span></div>
  <div class="card"><strong>INR {{printf "%.0f" .Totals.Funds}}</strong><span>Funds tracked</span></div>
</div>
<h2>Volunteer hours by month</h2>
{{range .MonthlyHours}}
<div class="bar-row"><span>{{.Month}}</span><div class="bar"><div style="width:{{.Height}}%"></div></div><span>{{printf "%.2f" .Hours}} h</span></div>
{{else}}<p class="muted">No contribution records for this reporting window.</p>{{end}}
<h2>Funded tasks by category</h2>
{{if .CategorySummary}}<table><thead><tr><th>Category</th><th>Completed tasks</th></tr></thead><tbody>
{{range .CategorySummary}}<tr><td>{{.Label}}</td><td>{{.Value}}</td></tr>{{end}}</tbody></table>
{{else}}<p class="muted">No completed tasks for these filters.</p>{{end}}
<h2>Operational indicators</h2>
<table><thead><tr><th>Indicator</th><th>Value</th></tr></thead><tbody>
{{range .OutcomeMetrics}}<tr><td><strong>{{.Label}}</strong><br><span class="muted">{{.Description}}</span></td><td class="metric-value">{{.Value}}</td></tr>{{end}}
</tbody></table>
<h2>Completed task receipts</h2>
{{range .ReceiptLines}}
<article class="receipt"><h3>{{.Title}}</h3><p class="muted">{{.LocationName}} · {{.CompletedAt}}</p>
<p>{{.Volunteers}} recorded volunteers · {{.ResponseHours}} h response time · {{.PeopleServed}} people reached (estimate)</p>
<p>{{.OutputMetric}}</p></article>
{{else}}<p class="muted">No completed task receipts for these filters.</p>{{end}}
{{if .Testimonials}}
<h2>Field summaries</h2>
{{range .Testimonials}}<article class="receipt"><p>{{.Quote}}</p><p class="muted">{{.Attribution}}</p></article>{{end}}
{{end}}
<h2>Reporting framework references</h2>
<table><tbody>{{range .FrameworkAlignment}}<tr><th>{{.Framework}}</th><td>{{.Focus}}</td></tr>{{end}}</tbody></table>
<p class="notes muted">Impact figures reflect recorded contributions and task completion estimates. Framework references are provided for reporting context. Post-intervention outcomes and formal compliance have not been verified.</p>
</body></html>`))
