package main

import (
	"fmt"
	"os"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/ostrakon-app/ostra/internal/apiclient"
	"github.com/ostrakon-app/ostra/internal/output"
)

var eventsCmd = &cobra.Command{
	Use:   "events",
	Short: "Manage events",
}

var (
	eventsFrom   string
	eventsTo     string
	eventsFilter string
	eventsSort   string
	eventsLimit  int
	eventsCursor string
)

var eventsListCmd = &cobra.Command{
	Use:   "list <trigger-or-alias>",
	Short: "List events for a trigger",
	Args:  cobra.ExactArgs(1),
	Annotations: map[string]string{
		outputCSVKey: outputCSVSupported,
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		params := &apiclient.GetTriggersIDEventsParams{
			From:   optStr(eventsFrom),
			To:     optStr(eventsTo),
			Filter: optStr(eventsFilter),
			Sort:   optStr(eventsSort),
			Cursor: optStr(eventsCursor),
		}
		if eventsLimit > 0 {
			limit := int64(eventsLimit)
			params.Limit = &limit
		}

		id, err := resolveTrigger(args[0])
		if err != nil {
			return err
		}

		var resp apiclient.DtoEventsListResponse
		httpResp, err := respond(&resp)(api.GetTriggersIDEvents(bg, id, params))
		if err != nil {
			return err
		}
		if httpResp.StatusCode != 200 {
			return handleAPIError(httpResp)
		}

		switch outFormat {
		case "json":
			f := output.NewJSONFormatter(os.Stdout, flagQuiet)
			var cursor *output.Cursor
			if resp.NextCursor != nil {
				cursor = &output.Cursor{Next: *resp.NextCursor, HasMore: resp.HasMore}
			}
			return f.WriteList(resp.Events, cursor)
		case "csv":
			f := output.NewCSVFormatter(os.Stdout)
			rows := make([][]string, len(resp.Events))
			for i, e := range resp.Events {
				rows[i] = []string{e.Time.Format("2006-01-02T15:04:05Z"), string(e.Metadata)}
			}
			return f.WriteTable([]string{"Time", "Metadata"}, rows)
		default:
			f := output.NewTableFormatter(os.Stdout)
			rows := make([][]string, len(resp.Events))
			for i, e := range resp.Events {
				meta := string(e.Metadata)
				if len(meta) > 60 {
					meta = meta[:57] + "..."
				}
				rows[i] = []string{e.Time.Format("2006-01-02 15:04:05"), meta}
			}
			f.WriteTable([]string{"Time", "Metadata"}, rows)
			if resp.HasMore && resp.NextCursor != nil {
				fmt.Printf("\nMore results available. Use --cursor %s\n", *resp.NextCursor)
			}
			return nil
		}
	},
}

var (
	statsFrom     string
	statsTo       string
	statsInterval string
	statsFilter   string
	statsMeasure  string
)

var eventsStatsCmd = &cobra.Command{
	Use:   "stats <trigger-or-alias>",
	Short: "Get aggregated stats for a trigger",
	Args:  cobra.ExactArgs(1),
	Annotations: map[string]string{
		outputCSVKey: outputCSVSupported,
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		params := &apiclient.GetTriggersIDStatsParams{
			From:     optStr(statsFrom),
			To:       optStr(statsTo),
			Interval: optStr(statsInterval),
			Filter:   optStr(statsFilter),
			Measure:  optStr(statsMeasure),
		}

		id, err := resolveTrigger(args[0])
		if err != nil {
			return err
		}

		var resp apiclient.DtoStatsResponse
		httpResp, err := respond(&resp)(api.GetTriggersIDStats(bg, id, params))
		if err != nil {
			return err
		}
		if httpResp.StatusCode != 200 {
			return handleAPIError(httpResp)
		}

		switch outFormat {
		case "json":
			f := output.NewJSONFormatter(os.Stdout, flagQuiet)
			return f.WriteObject(resp)
		case "csv":
			f := output.NewCSVFormatter(os.Stdout)
			header, rows := statsRows(resp)
			return f.WriteTable(header, rows)
		default:
			fmt.Printf("Trigger: %s\n", resp.TriggerID)
			fmt.Printf("Period:  %s → %s\n", resp.From, resp.To)
			if resp.TotalValue != nil {
				fmt.Printf("Measure: %s\n", deref(resp.Measure))
				fmt.Printf("Sum:     %s\n", formatMeasureValue(*resp.TotalValue))
				fmt.Printf("Events:  %d\n\n", resp.Total)
			} else {
				fmt.Printf("Total:   %d\n\n", resp.Total)
			}
			f := output.NewTableFormatter(os.Stdout)
			header, rows := statsRows(resp)
			return f.WriteTable(header, rows)
		}
	},
}

// statsRows lays out the buckets: Time and Count, plus Value with --measure sum:<key>
// (Count is then the number of events summed).
func statsRows(resp apiclient.DtoStatsResponse) ([]string, [][]string) {
	summed := resp.TotalValue != nil
	header := []string{"Time", "Count"}
	if summed {
		header = append(header, "Value")
	}
	rows := make([][]string, len(resp.Buckets))
	for i, b := range resp.Buckets {
		rows[i] = []string{b.Time, fmt.Sprintf("%d", b.Count)}
		if summed {
			value := ""
			if b.Value != nil {
				value = formatMeasureValue(*b.Value)
			}
			rows[i] = append(rows[i], value)
		}
	}
	return header, rows
}

// formatMeasureValue prints a sum without exponent or trailing zeros.
func formatMeasureValue(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func init() {
	initEventsSendFlags()

	eventsListCmd.Flags().StringVar(&eventsFrom, "from", "", "Start time (relative or RFC3339)")
	eventsListCmd.Flags().StringVar(&eventsTo, "to", "", "End time")
	eventsListCmd.Flags().StringVar(&eventsFilter, "filter", "", "Metadata filter (JSON)")
	eventsListCmd.Flags().StringVar(&eventsSort, "sort", "", "Sort order: asc or desc")
	eventsListCmd.Flags().IntVar(&eventsLimit, "limit", 0, "Max events to return")
	eventsListCmd.Flags().StringVar(&eventsCursor, "cursor", "", "Pagination cursor")

	eventsStatsCmd.Flags().StringVar(&statsFrom, "from", "", "Start time")
	eventsStatsCmd.Flags().StringVar(&statsTo, "to", "", "End time")
	eventsStatsCmd.Flags().StringVar(&statsInterval, "interval", "", "Bucket interval (e.g. 5m, 1h)")
	eventsStatsCmd.Flags().StringVar(&statsFilter, "filter", "", "Metadata filter (JSON)")
	eventsStatsCmd.Flags().StringVar(&statsMeasure, "measure", "", "Measure: count (default) or sum:<metadata key> (e.g. sum:cost_usd)")

	eventsCmd.AddCommand(eventsSendCmd, eventsListCmd, eventsStatsCmd, eventsStreamCmd)
	rootCmd.AddCommand(eventsCmd)
}
