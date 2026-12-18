package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/ilamparithi-in/matfix/internal/admin"
	"github.com/ilamparithi-in/matfix/internal/config"
	"github.com/ilamparithi-in/matfix/internal/correlation"
	"github.com/ilamparithi-in/matfix/internal/version"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

// # Global state

var socketPath string

// # HTTP client

// newClient returns an http.Client whose transport dials the admin UNIX socket
// or Windows named pipe. The request URL host is ignored; all connections go
// to socketPath.
func newClient() *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return admin.DialContext(ctx, socketPath)
			},
		},
		Timeout: 30 * time.Second,
	}
}

// adminBase is the fake base URL used for local admin IPC HTTP requests.
// The host value is arbitrary; the transport ignores it.
const adminBase = "http://matfix-admin"

// # Response types

type keyCreatedResp struct {
	ID        string `json:"id"`
	Key       string `json:"key"`
	Name      string `json:"name"`
	CreatedAt int64  `json:"created_at"`
}

type keyPermissions struct {
	Accounts     []string `json:"accounts,omitempty"`
	Routes       []string `json:"routes,omitempty"`
	Rooms        []string `json:"rooms,omitempty"`
	EventTypes   []string `json:"event_types,omitempty"`
	RateLimitRPS int      `json:"rate_limit_rps,omitempty"`
}

type keyEntry struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Permissions *keyPermissions `json:"permissions,omitempty"`
	CreatedAt   int64           `json:"created_at"`
	RevokedAt   *int64          `json:"revoked_at,omitempty"`
}

type listKeysResp struct {
	Keys []keyEntry `json:"keys"`
}

type accountEntry struct {
	ID        string `json:"id"`
	Available bool   `json:"available"`
	Error     string `json:"error,omitempty"`
}

type accountsResp struct {
	Accounts []accountEntry `json:"accounts"`
}

type queueResp struct {
	Queued     int `json:"queued"`
	Sending    int `json:"sending"`
	Failed     int `json:"failed"`
	DeadLetter int `json:"dead_letter"`
}

type subscriptionsResp struct {
	Asks     int `json:"asks"`
	Receives int `json:"receives"`
}

// # Helpers

// fmtTime converts a Unix millisecond timestamp to a UTC RFC3339 string.
func fmtTime(ms int64) string {
	return time.UnixMilli(ms).UTC().Format(time.RFC3339)
}

// checkError returns a descriptive error if resp carries a non-2xx status.
func checkError(resp *http.Response) error {
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	var e struct {
		Error string `json:"error"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&e)
	if e.Error != "" {
		return fmt.Errorf("%s (%s)", e.Error, resp.Status)
	}
	return fmt.Errorf("request failed: %s", resp.Status)
}

// doJSON sends method to url with a JSON-encoded body and returns the response.
func doJSON(method, url string, body any) (*http.Response, error) {
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(body); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(context.Background(), method, url, &buf)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	return newClient().Do(req)
}

// doGet sends a GET request to url and returns the response.
func doGet(url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	return newClient().Do(req)
}

// doPost sends a POST request with no body.
func doPost(url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, url, http.NoBody)
	if err != nil {
		return nil, err
	}
	return newClient().Do(req)
}

// doDelete sends a DELETE request.
func doDelete(url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodDelete, url, nil)
	if err != nil {
		return nil, err
	}
	return newClient().Do(req)
}

// nilIfEmpty returns nil when s is empty, enabling JSON omitempty on slices.
func nilIfEmpty(s []string) []string {
	if len(s) == 0 {
		return nil
	}
	return s
}

// # Entry point

func main() {
	root := &cobra.Command{
		Use:           "matfixctl",
		Short:         "Admin CLI for the matfix relay daemon",
		Long:          "matfixctl communicates with the matfix daemon over a UNIX domain socket or Windows named pipe.",
		Version:       version.Full(),
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.SetVersionTemplate("{{.Name}} {{.Version}}\n")
	root.PersistentFlags().StringVar(&socketPath, "socket", config.DefaultSocketPath(),
		"path to the matfix admin UNIX socket or Windows named pipe")

	root.AddCommand(keysCmd(), accountsCmd(), queueCmd(), subscriptionsCmd(), webhooksCmd())

	if err := root.Execute(); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

// # keys

func keysCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "keys",
		Short: "Manage API keys",
	}
	cmd.AddCommand(keysCreateCmd(), keysListCmd(), keysRevokeCmd(), keysRotateCmd())
	return cmd
}

func keysCreateCmd() *cobra.Command {
	var (
		name       string
		accounts   []string
		routes     []string
		rooms      []string
		eventTypes []string
		rateLimit  int
	)

	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a new API key",
		RunE: func(cmd *cobra.Command, args []string) error {
			var perms *keyPermissions
			if len(accounts)+len(routes)+len(rooms)+len(eventTypes)+rateLimit > 0 {
				perms = &keyPermissions{
					Accounts:     nilIfEmpty(accounts),
					Routes:       nilIfEmpty(routes),
					Rooms:        nilIfEmpty(rooms),
					EventTypes:   nilIfEmpty(eventTypes),
					RateLimitRPS: rateLimit,
				}
			}

			body := struct {
				Name        string          `json:"name"`
				Permissions *keyPermissions `json:"permissions,omitempty"`
			}{Name: name, Permissions: perms}

			resp, err := doJSON(http.MethodPost, adminBase+"/keys", body)
			if err != nil {
				return fmt.Errorf("connect: %w", err)
			}
			defer resp.Body.Close()
			if err := checkError(resp); err != nil {
				return err
			}

			var result keyCreatedResp
			if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
				return err
			}

			fmt.Printf("Key ID:     %s\n", result.ID)
			fmt.Printf("Name:       %s\n", result.Name)
			fmt.Printf("Key:        %s\n", result.Key)
			fmt.Printf("            (save this - it will not be shown again)\n")
			fmt.Printf("Created At: %s\n", fmtTime(result.CreatedAt))
			return nil
		},
	}

	cmd.Flags().StringVar(&name, "name", "", "key name (required)")
	cmd.Flags().StringSliceVar(&accounts, "accounts", nil,
		"account IDs this key may act on (default: any)")
	cmd.Flags().StringSliceVar(&routes, "routes", nil,
		"routes this key may access: send,receive,ask,admin (default: any)")
	cmd.Flags().StringSliceVar(&rooms, "rooms", nil,
		"room IDs this key may target (default: any)")
	cmd.Flags().StringSliceVar(&eventTypes, "event-types", nil,
		"inbound event types this key may subscribe to (default: any)")
	cmd.Flags().IntVar(&rateLimit, "rate-limit", 0,
		"per-key rate limit in requests/sec (0 = server default)")
	_ = cmd.MarkFlagRequired("name")

	return cmd
}

func keysListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List all API keys",
		RunE: func(cmd *cobra.Command, args []string) error {
			resp, err := doGet(adminBase + "/keys")
			if err != nil {
				return fmt.Errorf("connect: %w", err)
			}
			defer resp.Body.Close()
			if err := checkError(resp); err != nil {
				return err
			}

			var result listKeysResp
			if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
				return err
			}

			if len(result.Keys) == 0 {
				fmt.Println("No API keys.")
				return nil
			}

			fmt.Printf("%-36s  %-20s  %-20s  %-20s  %s\n",
				"ID", "Name", "Created At", "Revoked At", "Routes")
			fmt.Println(strings.Repeat("-", 115))
			for _, k := range result.Keys {
				revoked := "-"
				if k.RevokedAt != nil {
					revoked = fmtTime(*k.RevokedAt)
				}
				routes := "any"
				if k.Permissions != nil && len(k.Permissions.Routes) > 0 {
					routes = strings.Join(k.Permissions.Routes, ",")
				}
				fmt.Printf("%-36s  %-20s  %-20s  %-20s  %s\n",
					k.ID, k.Name, fmtTime(k.CreatedAt), revoked, routes)
			}
			return nil
		},
	}
}

func keysRevokeCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "revoke <id>",
		Short: "Revoke an API key",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			resp, err := doDelete(adminBase + "/keys/" + args[0])
			if err != nil {
				return fmt.Errorf("connect: %w", err)
			}
			defer resp.Body.Close()
			if err := checkError(resp); err != nil {
				return err
			}
			fmt.Printf("Key %s revoked.\n", args[0])
			return nil
		},
	}
}

func keysRotateCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "rotate <id>",
		Short: "Revoke a key and issue a replacement with the same name and permissions",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			resp, err := doPost(adminBase + "/keys/" + args[0] + "/rotate")
			if err != nil {
				return fmt.Errorf("connect: %w", err)
			}
			defer resp.Body.Close()
			if err := checkError(resp); err != nil {
				return err
			}

			var result keyCreatedResp
			if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
				return err
			}

			fmt.Printf("Old key %s revoked.\n\n", args[0])
			fmt.Printf("New Key ID: %s\n", result.ID)
			fmt.Printf("Name:       %s\n", result.Name)
			fmt.Printf("Key:        %s\n", result.Key)
			fmt.Printf("            (save this - it will not be shown again)\n")
			fmt.Printf("Created At: %s\n", fmtTime(result.CreatedAt))
			return nil
		},
	}
}

// # accounts

func accountsCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "accounts",
		Short: "Show account availability status",
		RunE: func(cmd *cobra.Command, args []string) error {
			resp, err := doGet(adminBase + "/accounts")
			if err != nil {
				return fmt.Errorf("connect: %w", err)
			}
			defer resp.Body.Close()
			if err := checkError(resp); err != nil {
				return err
			}

			var result accountsResp
			if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
				return err
			}

			if len(result.Accounts) == 0 {
				fmt.Println("No accounts configured.")
				return nil
			}

			fmt.Printf("%-40s  %-12s  %s\n", "ID", "Status", "Error")
			fmt.Println(strings.Repeat("-", 80))
			for _, a := range result.Accounts {
				status := "available"
				if !a.Available {
					status = "failed"
				}
				fmt.Printf("%-40s  %-12s  %s\n", a.ID, status, a.Error)
			}
			return nil
		},
	}
}

// # queue

func queueCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "queue",
		Short: "Inspect and manage the outbound message delivery queue",
		RunE: func(cmd *cobra.Command, args []string) error {
			resp, err := doGet(adminBase + "/queue")
			if err != nil {
				return fmt.Errorf("connect: %w", err)
			}
			defer resp.Body.Close()
			if err := checkError(resp); err != nil {
				return err
			}

			var result queueResp
			if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
				return err
			}

			fmt.Printf("Queued:      %d\n", result.Queued)
			fmt.Printf("Sending:     %d\n", result.Sending)
			fmt.Printf("Failed:      %d\n", result.Failed)
			fmt.Printf("Dead Letter: %d\n", result.DeadLetter)
			return nil
		},
	}

	cmd.AddCommand(
		queueDeadLetterCmd(),
		queueRedriveCmd(),
		queueRedriveAllCmd(),
	)
	return cmd
}

func queueDeadLetterCmd() *cobra.Command {
	var accountID string
	var limit int
	cmd := &cobra.Command{
		Use:   "dead-letter",
		Short: "List dead-lettered outbound message jobs",
		RunE: func(cmd *cobra.Command, args []string) error {
			endpoint := adminBase + "/queue/dead-letter"
			values := url.Values{}
			if accountID != "" {
				values.Set("account_id", accountID)
			}
			if limit > 0 {
				values.Set("limit", strconv.Itoa(limit))
			}
			if len(values) > 0 {
				endpoint += "?" + values.Encode()
			}

			resp, err := doGet(endpoint)
			if err != nil {
				return fmt.Errorf("connect: %w", err)
			}
			defer resp.Body.Close()
			if err := checkError(resp); err != nil {
				return err
			}

			var jobs []struct {
				ID         string `json:"id"`
				AccountID  string `json:"account_id"`
				RoomID     string `json:"room_id"`
				RetryCount int    `json:"retry_count"`
				LastError  string `json:"last_error"`
				UpdatedAt  int64  `json:"updated_at"`
			}
			if err := json.NewDecoder(resp.Body).Decode(&jobs); err != nil {
				return err
			}

			if len(jobs) == 0 {
				fmt.Println("No dead-letter jobs found.")
				return nil
			}

			fmt.Printf("%-36s  %-10s  %-24s  %-7s  %s\n", "JOB ID", "ACCOUNT", "ROOM", "RETRIES", "LAST ERROR")
			fmt.Println(strings.Repeat("-", 100))
			for _, j := range jobs {
				errStr := j.LastError
				if len(errStr) > 40 {
					errStr = errStr[:37] + "..."
				}
				fmt.Printf("%-36s  %-10s  %-24s  %-7d  %s\n", j.ID, j.AccountID, j.RoomID, j.RetryCount, errStr)
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&accountID, "account", "a", "", "Filter by Matrix account ID")
	cmd.Flags().IntVarP(&limit, "limit", "n", 50, "Maximum number of jobs to return")
	return cmd
}

func queueRedriveCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "redrive <id>",
		Short: "Schedule a dead-lettered message job for immediate retry",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]
			resp, err := doPost(adminBase + "/queue/redrive/" + id)
			if err != nil {
				return fmt.Errorf("connect: %w", err)
			}
			defer resp.Body.Close()
			if err := checkError(resp); err != nil {
				return err
			}
			fmt.Printf("Message queue job %q scheduled for retry.\n", id)
			return nil
		},
	}
}

func queueRedriveAllCmd() *cobra.Command {
	var accountID string
	cmd := &cobra.Command{
		Use:   "redrive-all",
		Short: "Schedule all dead-lettered message jobs for immediate retry",
		RunE: func(cmd *cobra.Command, args []string) error {
			endpoint := adminBase + "/queue/redrive-all"
			if accountID != "" {
				endpoint += "?account_id=" + url.QueryEscape(accountID)
			}
			resp, err := doPost(endpoint)
			if err != nil {
				return fmt.Errorf("connect: %w", err)
			}
			defer resp.Body.Close()
			if err := checkError(resp); err != nil {
				return err
			}
			var res struct {
				Count int64 `json:"count"`
			}
			if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
				return err
			}
			fmt.Printf("Redrove %d dead-letter message queue jobs.\n", res.Count)
			return nil
		},
	}
	cmd.Flags().StringVarP(&accountID, "account", "a", "", "Filter by Matrix account ID")
	return cmd
}

// # subscriptions

func subscriptionsCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "subscriptions",
		Short: "Show active ask and receive subscriptions",
		RunE: func(cmd *cobra.Command, args []string) error {
			resp, err := doGet(adminBase + "/subscriptions")
			if err != nil {
				return fmt.Errorf("connect: %w", err)
			}
			defer resp.Body.Close()
			if err := checkError(resp); err != nil {
				return err
			}

			var result subscriptionsResp
			if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
				return err
			}

			fmt.Printf("Asks:     %d\n", result.Asks)
			fmt.Printf("Receives: %d\n", result.Receives)
			return nil
		},
	}
}

// # webhooks

type webhookRuleEntry struct {
	ID      string                 `json:"id"`
	URL     string                 `json:"url"`
	Filter  correlation.FilterNode `json:"filter"`
	Timeout string                 `json:"timeout,omitempty"`
}

func webhooksCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "webhooks",
		Short: "Manage outbound webhook rules and retry queue",
	}
	cmd.AddCommand(
		webhooksListCmd(),
		webhooksInspectCmd(),
		webhooksCreateCmd(),
		webhooksDeleteCmd(),
		webhooksReloadCmd(),
		webhooksQueueCmd(),
		webhooksRedriveCmd(),
		webhooksRedriveAllCmd(),
	)
	return cmd
}

func webhooksListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List all configured webhook rules",
		RunE: func(cmd *cobra.Command, args []string) error {
			resp, err := doGet(adminBase + "/webhooks")
			if err != nil {
				return fmt.Errorf("connect: %w", err)
			}
			defer resp.Body.Close()
			if err := checkError(resp); err != nil {
				return err
			}
			var rules []webhookRuleEntry
			if err := json.NewDecoder(resp.Body).Decode(&rules); err != nil {
				return err
			}
			if len(rules) == 0 {
				fmt.Println("No webhooks configured.")
				return nil
			}
			fmt.Printf("%-24s  %-35s  %-20s  %s\n", "ID", "URL", "Rooms", "Event Types")
			fmt.Println(strings.Repeat("-", 90))
			for _, r := range rules {
				var rooms []string
				if r.Filter.RoomID != nil && len(r.Filter.RoomID.Include) > 0 {
					rooms = r.Filter.RoomID.Include
				}
				roomsStr := strings.Join(rooms, ", ")
				if roomsStr == "" {
					roomsStr = "*"
				}
				var eventTypes []string
				if r.Filter.EventType != nil && len(r.Filter.EventType.Include) > 0 {
					eventTypes = r.Filter.EventType.Include
				}
				evStr := strings.Join(eventTypes, ", ")
				if evStr == "" {
					evStr = "*"
				}
				fmt.Printf("%-24s  %-35s  %-20s  %s\n", r.ID, r.URL, roomsStr, evStr)
			}
			return nil
		},
	}
}

func webhooksInspectCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "inspect <id>",
		Short: "Inspect a webhook rule",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]
			resp, err := doGet(adminBase + "/webhooks/" + id)
			if err != nil {
				return fmt.Errorf("connect: %w", err)
			}
			defer resp.Body.Close()
			if err := checkError(resp); err != nil {
				return err
			}
			var out bytes.Buffer
			var raw any
			if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
				return err
			}
			enc := json.NewEncoder(&out)
			enc.SetIndent("", "  ")
			if err := enc.Encode(raw); err != nil {
				return err
			}
			fmt.Print(out.String())
			return nil
		},
	}
}

func webhooksCreateCmd() *cobra.Command {
	var filePath string
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create or update a webhook rule from a YAML or JSON file",
		RunE: func(cmd *cobra.Command, args []string) error {
			if filePath == "" {
				return fmt.Errorf("--file is required")
			}
			var data []byte
			var err error
			if filePath == "-" {
				data, err = io.ReadAll(os.Stdin)
			} else {
				data, err = os.ReadFile(filePath)
			}
			if err != nil {
				return fmt.Errorf("read file: %w", err)
			}
			var rule any
			if err := yaml.Unmarshal(data, &rule); err != nil {
				return fmt.Errorf("parse rule: %w", err)
			}
			if ruleMap, ok := rule.(map[string]any); ok {
				if _, ok := ruleMap["webhooks"]; ok {
					return fmt.Errorf("file contains multiple webhooks under 'webhooks:'; use 'matfixctl webhooks reload' to load the full webhooks.yaml file, or specify a single webhook rule to create/update")
				}
			}
			resp, err := doJSON(http.MethodPost, adminBase+"/webhooks", rule)
			if err != nil {
				return fmt.Errorf("connect: %w", err)
			}
			defer resp.Body.Close()
			if err := checkError(resp); err != nil {
				return err
			}
			var created struct {
				ID  string `json:"id"`
				URL string `json:"url"`
			}
			_ = json.NewDecoder(resp.Body).Decode(&created)
			fmt.Printf("Webhook %q created successfully (%s)\n", created.ID, created.URL)
			return nil
		},
	}
	cmd.Flags().StringVarP(&filePath, "file", "f", "", "path to YAML or JSON file containing the webhook rule ('-' for stdin)")
	return cmd
}

func webhooksDeleteCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "delete <id>",
		Short: "Delete a webhook rule",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]
			resp, err := doDelete(adminBase + "/webhooks/" + id)
			if err != nil {
				return fmt.Errorf("connect: %w", err)
			}
			defer resp.Body.Close()
			if err := checkError(resp); err != nil {
				return err
			}
			fmt.Printf("Webhook %q deleted.\n", id)
			return nil
		},
	}
}

func webhooksReloadCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "reload",
		Short: "Reload webhook rules from disk",
		RunE: func(cmd *cobra.Command, args []string) error {
			resp, err := doPost(adminBase + "/webhooks/reload")
			if err != nil {
				return fmt.Errorf("connect: %w", err)
			}
			defer resp.Body.Close()
			if err := checkError(resp); err != nil {
				return err
			}
			var res struct {
				Reloaded bool `json:"reloaded"`
				Count    int  `json:"count"`
			}
			_ = json.NewDecoder(resp.Body).Decode(&res)
			fmt.Printf("Webhook rules reloaded successfully (%d active rules).\n", res.Count)
			return nil
		},
	}
}

func webhooksQueueCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "queue",
		Short: "Show webhook retry queue depth",
		RunE: func(cmd *cobra.Command, args []string) error {
			resp, err := doGet(adminBase + "/webhooks/queue")
			if err != nil {
				return fmt.Errorf("connect: %w", err)
			}
			defer resp.Body.Close()
			if err := checkError(resp); err != nil {
				return err
			}
			var res struct {
				Failed     int `json:"failed"`
				Sending    int `json:"sending"`
				DeadLetter int `json:"dead_letter"`
			}
			if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
				return err
			}
			fmt.Printf("Sending:           %d\n", res.Sending)
			fmt.Printf("Failed (retrying): %d\n", res.Failed)
			fmt.Printf("Dead Letter:       %d\n", res.DeadLetter)
			return nil
		},
	}
}

func webhooksRedriveCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "redrive <id>",
		Short: "Schedule a dead-lettered webhook queue entry for immediate retry",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]
			resp, err := doPost(adminBase + "/webhooks/queue/redrive/" + id)
			if err != nil {
				return fmt.Errorf("connect: %w", err)
			}
			defer resp.Body.Close()
			if err := checkError(resp); err != nil {
				return err
			}
			fmt.Printf("Webhook queue entry %q scheduled for retry.\n", id)
			return nil
		},
	}
}

func webhooksRedriveAllCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "redrive-all",
		Short: "Schedule all dead-lettered webhook queue entries for immediate retry",
		RunE: func(cmd *cobra.Command, args []string) error {
			resp, err := doPost(adminBase + "/webhooks/queue/redrive-all")
			if err != nil {
				return fmt.Errorf("connect: %w", err)
			}
			defer resp.Body.Close()
			if err := checkError(resp); err != nil {
				return err
			}
			var res struct {
				Count int64 `json:"count"`
			}
			_ = json.NewDecoder(resp.Body).Decode(&res)
			fmt.Printf("Redrove %d dead-lettered webhook entries.\n", res.Count)
			return nil
		},
	}
}
