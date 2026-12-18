// Package csr builds corporate impact reports from recorded contributions and tasks.
package csr

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/carrie-proane/HelpHive/backend/internal/task"
	"github.com/carrie-proane/HelpHive/backend/internal/values"
)

var (
	ErrInvalidDates    = errors.New("choose a valid start and end date")
	ErrCompanyNotFound = errors.New("company not found")
	ErrReportNotFound  = errors.New("report not found")
)

type Filters struct {
	StartDate string `json:"startDate"`
	EndDate   string `json:"endDate"`
	NGOID     string `json:"ngoId"`
}

type DateRange struct {
	Filters
	Start        *time.Time
	EndExclusive *time.Time
}

// DateRange treats the date picker as an inclusive range of UTC calendar days.
func (f Filters) DateRange() (DateRange, error) {
	f.StartDate, f.EndDate, f.NGOID = strings.TrimSpace(f.StartDate), strings.TrimSpace(f.EndDate), strings.TrimSpace(f.NGOID)
	result := DateRange{Filters: f}
	for _, input := range []struct {
		value   string
		target  **time.Time
		nextDay bool
	}{
		{f.StartDate, &result.Start, false},
		{f.EndDate, &result.EndExclusive, true},
	} {
		if input.value == "" {
			continue
		}
		date, err := time.Parse(time.DateOnly, input.value)
		if err != nil || date.Year() < 1 {
			return DateRange{}, ErrInvalidDates
		}
		if input.nextDay {
			date = date.AddDate(0, 0, 1)
		}
		*input.target = &date
	}
	if result.Start != nil && result.EndExclusive != nil && !result.Start.Before(*result.EndExclusive) {
		return DateRange{}, ErrInvalidDates
	}
	return result, nil
}

type Company struct {
	ID      string          `json:"id"`
	Name    string          `json:"name"`
	Details json.RawMessage `json:"details"`
}

type Contribution struct {
	Date           time.Time
	VolunteerHours float64
	Funds          float64
}

type CompletedTask struct {
	Work           task.Work
	VolunteerCount int
}

type Totals struct {
	VolunteerHours float64 `json:"volunteerHours"`
	Funds          float64 `json:"funds"`
	PeopleServed   int     `json:"peopleServed"`
	TasksFunded    int     `json:"tasksFunded"`
}

type MonthlyHours struct {
	Month  string  `json:"month"`
	Hours  float64 `json:"hours"`
	Height int     `json:"height"`
}

type Category struct {
	Label string `json:"label"`
	Value int    `json:"value"`
}

type Receipt struct {
	Title         string   `json:"title"`
	LocationName  string   `json:"locationName"`
	Volunteers    int      `json:"volunteers"`
	PeopleServed  int      `json:"peopleServed"`
	OutputMetric  string   `json:"outputMetric"`
	OutcomeMetric string   `json:"outcomeMetric"`
	ResponseHours int      `json:"responseHours"`
	FrameworkTags []string `json:"frameworkTags"`
	CompletedAt   string   `json:"completedAt"`
}

type OutcomeMetric struct {
	Label       string `json:"label"`
	Value       string `json:"value"`
	Description string `json:"description"`
}

type Framework struct {
	Framework string `json:"framework"`
	Focus     string `json:"focus"`
}

type FieldSummary struct {
	Quote       string `json:"quote"`
	Attribution string `json:"attribution"`
}

type Stats struct {
	Company            Company         `json:"company"`
	Filters            Filters         `json:"filters"`
	Totals             Totals          `json:"totals"`
	Categories         map[string]int  `json:"categories"`
	CategorySummary    []Category      `json:"categorySummary"`
	MonthlyHours       []MonthlyHours  `json:"monthlyHours"`
	ReceiptLines       []Receipt       `json:"receiptLines"`
	OutcomeMetrics     []OutcomeMetric `json:"outcomeMetrics"`
	FrameworkAlignment []Framework     `json:"frameworkAlignment"`
	Testimonials       []FieldSummary  `json:"testimonials"`
	Narrative          string          `json:"narrative"`
}

func BuildStats(company Company, dates DateRange, contributions []Contribution, tasks []CompletedTask) Stats {
	result := Stats{
		Company: company, Filters: dates.Filters,
		Categories: make(map[string]int), CategorySummary: make([]Category, 0),
		MonthlyHours: makeMonthlyHours(contributions, dates),
		ReceiptLines: make([]Receipt, 0, len(tasks)), Testimonials: make([]FieldSummary, 0, min(3, len(tasks))),
		FrameworkAlignment: []Framework{
			{"GRI 203", "Infrastructure and community benefit"},
			{"GRI 413", "Local community engagement and response impact"},
			{"SASB Community Impact", "Comparable outputs and outcomes for board reporting"},
		},
	}
	for _, item := range contributions {
		result.Totals.VolunteerHours += item.VolunteerHours
		result.Totals.Funds += item.Funds
	}
	result.Totals.VolunteerHours = math.Round(result.Totals.VolunteerHours*10) / 10
	result.Totals.Funds = math.Round(result.Totals.Funds)
	result.Totals.TasksFunded = len(tasks)

	var within72h, buddyCoverage int
	for _, item := range tasks {
		work := item.Work
		receipt := buildReceipt(item)
		result.ReceiptLines = append(result.ReceiptLines, receipt)
		result.Totals.PeopleServed += receipt.PeopleServed
		result.Categories[work.Type]++
		if receipt.ResponseHours <= 72 {
			within72h++
		}
		if work.RequiresBuddy() && item.VolunteerCount >= 2 {
			buddyCoverage++
		}
		if len(result.Testimonials) < 3 {
			result.Testimonials = append(result.Testimonials, FieldSummary{
				Quote:       fmt.Sprintf("%s teams closed %s with %d recorded volunteers in %dh.", receipt.LocationName, strings.ToLower(receipt.Title), receipt.Volunteers, receipt.ResponseHours),
				Attribution: receipt.LocationName + " field summary",
			})
		}
	}
	keys := make([]string, 0, len(result.Categories))
	for key := range result.Categories {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	for _, key := range keys {
		result.CategorySummary = append(result.CategorySummary, Category{values.TitleCase(key), result.Categories[key]})
	}
	efficiency := 0.0
	if result.Totals.VolunteerHours != 0 {
		efficiency = math.Round(float64(result.Totals.PeopleServed)/result.Totals.VolunteerHours*100) / 10
	}
	result.OutcomeMetrics = []OutcomeMetric{
		{"Response completed within 72h", fmt.Sprintf("%d/%d", within72h, len(tasks)), "Time from recorded intake to task completion."},
		{"High-risk tasks with buddy coverage", strconv.Itoa(buddyCoverage), "High-risk tasks with at least two recorded, non-cancelled volunteer assignments."},
		{"People reached per 10 volunteer hours", strconv.FormatFloat(efficiency, 'f', -1, 64), "Estimated reach relative to tracked contribution hours."},
	}
	window := "across the full reporting window"
	if dates.StartDate != "" || dates.EndDate != "" {
		start, end := dates.StartDate, dates.EndDate
		if start == "" {
			start = "the start"
		}
		if end == "" {
			end = "the latest data"
		}
		window = fmt.Sprintf("between %s and %s", start, end)
	}
	taskLabel := "tasks"
	if result.Totals.TasksFunded == 1 {
		taskLabel = "task"
	}
	result.Narrative = fmt.Sprintf("%s logged %.1f volunteer hours, completed %d funded %s, and reached an estimated %d people %s.",
		company.Name, result.Totals.VolunteerHours, result.Totals.TasksFunded, taskLabel, result.Totals.PeopleServed, window)
	if dates.NGOID != "" {
		result.Narrative += " Task metrics reflect the selected NGO. Contributions are company-wide."
	}
	return result
}

func makeMonthlyHours(contributions []Contribution, dates DateRange) []MonthlyHours {
	buckets := make(map[time.Time]float64)
	for _, item := range contributions {
		month := monthStart(item.Date)
		buckets[month] += item.VolunteerHours
	}
	months := make([]time.Time, 0, len(buckets))
	for month := range buckets {
		months = append(months, month)
	}
	slices.SortFunc(months, time.Time.Compare)
	// Give short series context and preserve the year when a range crosses December.
	if len(months) > 0 && len(months) < 4 {
		first, last := months[0], months[len(months)-1]
		start, end := first.AddDate(0, -2, 0), last.AddDate(0, 2, 0)
		if dates.Start != nil && start.Before(monthStart(*dates.Start)) {
			start = monthStart(*dates.Start)
		}
		if dates.EndExclusive != nil {
			limit := monthStart(dates.EndExclusive.AddDate(0, 0, -1))
			if end.After(limit) {
				end = limit
			}
		}
		if !end.After(start.AddDate(1, 0, 0)) {
			months = months[:0]
			for month := start; !month.After(end); month = month.AddDate(0, 1, 0) {
				months = append(months, month)
			}
		}
	}
	peak := 1.0
	for _, hours := range buckets {
		peak = max(peak, hours)
	}
	format := "Jan"
	if len(months) > 0 && months[0].Year() != months[len(months)-1].Year() {
		format = "Jan 2006"
	}
	series := make([]MonthlyHours, 0, len(months))
	for _, month := range months {
		hours := buckets[month]
		series = append(series, MonthlyHours{month.Format(format), hours, max(0, int(math.Round(hours/peak*100)))})
	}
	return series
}

func monthStart(date time.Time) time.Time {
	date = date.UTC()
	return time.Date(date.Year(), date.Month(), 1, 0, 0, 0, 0, time.UTC)
}

func buildReceipt(item CompletedTask) Receipt {
	work := item.Work
	people := max(0, work.PeopleServed)
	output := fmt.Sprintf("%d people supported (estimate)", people)
	switch work.Type {
	case "water":
		output = fmt.Sprintf("%d people reached by water support (estimate)", people)
	case "medical":
		output = fmt.Sprintf("%d people reached by medical support (estimate)", people)
	case "food":
		output = fmt.Sprintf("%d people reached by food support (estimate)", people)
	}
	completed := work.CompletedAt.UTC()
	responseHours := max(1, int(math.Round(completed.Sub(work.CreatedAt).Hours())))
	return Receipt{
		Title: work.Title, LocationName: work.LocationName, Volunteers: item.VolunteerCount,
		PeopleServed: people, OutputMetric: output, ResponseHours: responseHours,
		OutcomeMetric: "Task completion was recorded. Post-intervention outcomes were not measured.",
		FrameworkTags: []string{"GRI 203", "GRI 413", "SASB Community Impact"},
		CompletedAt:   completed.Format("2/1/2006"),
	}
}
