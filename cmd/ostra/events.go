package main

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/hokanosekai/becounted/api/internal/adapter/api/dto"
	"github.com/hokanosekai/becounted/api/internal/cli/output"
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
	Use:   "list <trigger-id>",
	Short: "List events for a trigger",
	Args:  cobra.ExactArgs(1),
	Annotations: map[string]string{
		outputCSVKey: outputCSVSupported,
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		query := map[string]string{
			"from":   eventsFrom,
			"to":     eventsTo,
			"filter": eventsFilter,
			"sort":   eventsSort,
			"cursor": eventsCursor,
		}
		if eventsLimit > 0 {
			query["limit"] = fmt.Sprintf("%d", eventsLimit)
		}

		var resp dto.EventsListResponse
		httpResp, err := apiClient.Get("/triggers/"+args[0]+"/events", query, &resp)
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
)

var eventsStatsCmd = &cobra.Command{
	Use:   "stats <trigger-id>",
	Short: "Get aggregated stats for a trigger",
	Args:  cobra.ExactArgs(1),
	Annotations: map[string]string{
		outputCSVKey: outputCSVSupported,
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		query := map[string]string{
			"from":     statsFrom,
			"to":       statsTo,
			"interval": statsInterval,
			"filter":   statsFilter,
		}

		var resp dto.StatsResponse
		httpResp, err := apiClient.Get("/triggers/"+args[0]+"/stats", query, &resp)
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
			rows := make([][]string, len(resp.Buckets))
			for i, b := range resp.Buckets {
				rows[i] = []string{b.Time, fmt.Sprintf("%d", b.Count)}
			}
			return f.WriteTable([]string{"Time", "Count"}, rows)
		default:
			fmt.Printf("Trigger: %s\n", resp.TriggerID)
			fmt.Printf("Period:  %s → %s\n", resp.From, resp.To)
			fmt.Printf("Total:   %d\n\n", resp.Total)
			f := output.NewTableFormatter(os.Stdout)
			rows := make([][]string, len(resp.Buckets))
			for i, b := range resp.Buckets {
				rows[i] = []string{b.Time, fmt.Sprintf("%d", b.Count)}
			}
			return f.WriteTable([]string{"Time", "Count"}, rows)
		}
	},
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

	eventsCmd.AddCommand(eventsSendCmd, eventsListCmd, eventsStatsCmd, eventsStreamCmd)
	rootCmd.AddCommand(eventsCmd)
}
