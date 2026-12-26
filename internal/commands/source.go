package commands

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/nicolasacchi/gumlet/internal/client"
	"github.com/spf13/cobra"
)

var (
	sourceCreateName      string
	sourceCreateType      string
	sourceCreateNamespace string
	sourceCreateCDNType   string
	sourceCreateOriginURL string
	sourceCreateBucket    string
	sourceCreateRegion    string
	sourceCreateAccessKey string
	sourceCreateSecretKey string

	sourceCreateServiceKeyFile string
)

func init() {
	rootCmd.AddCommand(sourceCmd)
	sourceCmd.AddCommand(sourceListCmd)
	sourceCmd.AddCommand(sourceDescribeCmd)
	sourceCmd.AddCommand(sourceCreateCmd)
	sourceCmd.AddCommand(sourceUpdateCmd)
	sourceCmd.AddCommand(sourceDeleteCmd)

	sourceCreateCmd.Flags().StringVar(&sourceCreateName, "name", "", "Source name. Not in the API reference: the API may ignore it")
	sourceCreateCmd.Flags().StringVar(&sourceCreateType, "type", "", "Source type: webfolder (or web_folder), aws (or s3), dostorage (or do_spaces), gcs (required)")
	sourceCreateCmd.Flags().StringVar(&sourceCreateNamespace, "namespace", "", "Subdomain namespace, becomes <namespace>.gumlet.io (required)")
	sourceCreateCmd.Flags().StringVar(&sourceCreateCDNType, "cdn-type", "", "CDN type. Not in the API reference: the API may ignore it")
	sourceCreateCmd.Flags().StringVar(&sourceCreateOriginURL, "origin-url", "", "Origin URL (webfolder)")
	sourceCreateCmd.Flags().StringVar(&sourceCreateBucket, "bucket", "", "Bucket name (aws, dostorage, gcs)")
	sourceCreateCmd.Flags().StringVar(&sourceCreateRegion, "region", "", "Bucket region (aws, dostorage)")
	sourceCreateCmd.Flags().StringVar(&sourceCreateAccessKey, "access-key", "", "Access key (aws, dostorage)")
	sourceCreateCmd.Flags().StringVar(&sourceCreateSecretKey, "secret-key", "", "Secret key (aws, dostorage)")
	sourceCreateCmd.Flags().StringVar(&sourceCreateServiceKeyFile, "service-account-key-file", "", "File with the JSON key of the service account (gcs)")
	_ = sourceCreateCmd.MarkFlagRequired("type")
	_ = sourceCreateCmd.MarkFlagRequired("namespace")

	sourceUpdateCmd.Flags().StringVar(&sourceCreateName, "name", "", "New source name. In the example of the API reference, but not in its list of fields: the API may ignore it")
	sourceUpdateCmd.Flags().StringVar(&sourceCreateOriginURL, "origin-url", "", "New origin URL (webfolder sources only)")
}

var sourceCmd = &cobra.Command{
	Use:   "source",
	Short: "Manage image sources",
}

var sourceListCmd = &cobra.Command{
	Use:   "list",
	Short: "List all image sources",
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := getClient()
		if err != nil {
			return err
		}
		data, err := c.Get(context.Background(), "v1/image/sources", nil)
		if err != nil {
			return err
		}
		// API returns {"all_sources": [...]} — unwrap to array
		var wrapper map[string]json.RawMessage
		if json.Unmarshal(data, &wrapper) == nil {
			if sources, ok := wrapper["all_sources"]; ok {
				data = sources
			}
		}
		return printData("source.list", data)
	},
}

// sourcePath is the API path of a source. An empty id is refused: its path would
// be that of the collection, where a POST creates a source.
func sourcePath(id string) (string, error) {
	if strings.TrimSpace(id) == "" {
		return "", validationError("the source id is empty", "see gumlet source list")
	}
	return "v1/image/sources/" + url.PathEscape(id), nil
}

var sourceDescribeCmd = &cobra.Command{
	Use:   "describe <source-id>",
	Short: "Show details for a specific source",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		path, err := sourcePath(args[0])
		if err != nil {
			return err
		}
		c, err := getClient()
		if err != nil {
			return err
		}
		data, err := c.Get(context.Background(), path, nil)
		if err != nil {
			return err
		}
		return printData("", data)
	},
}

// sourceConfigs has, for each source type that create supports, the flags it
// needs and their names in the API's config object, which is named as the type.
var sourceConfigs = map[string]map[string]string{
	"webfolder": {"origin-url": "base_url"},
	"aws":       {"bucket": "bucket_name", "region": "bucket_region", "access-key": "access_key", "secret-key": "secret"},
	"dostorage": {"bucket": "bucket_name", "region": "bucket_region", "access-key": "access_key", "secret-key": "secret"},
	"gcs":       {"bucket": "bucket_name", "service-account-key-file": "service_account_key"},
}

// sourceTypeAliases are the names that gumlet used before those of the API.
var sourceTypeAliases = map[string]string{"web_folder": "webfolder", "s3": "aws", "do_spaces": "dostorage"}

var sourceCreateCmd = &cobra.Command{
	Use:   "create",
	Short: "Create a new image source",
	Long: `Create an image source. Each type needs all of its flags:

  webfolder          --origin-url
  aws, dostorage     --bucket --region --access-key --secret-key
  gcs                --bucket --service-account-key-file

Examples:
  gumlet source create --type webfolder --namespace my-web --origin-url https://example.com/images
  gumlet source create --type aws --namespace my-sub --bucket my-bucket --region us-east-1 --access-key AKID --secret-key SECRET`,
	RunE: func(cmd *cobra.Command, args []string) error {
		apiType := sourceCreateType
		if name, ok := sourceTypeAliases[apiType]; ok {
			apiType = name
		}
		sourceConfig, err := sourceCreateConfig(cmd, apiType)
		if err != nil {
			return err
		}

		body := map[string]any{
			"type":      apiType,
			"namespace": sourceCreateNamespace,
			apiType:     sourceConfig,
		}
		if sourceCreateName != "" {
			body["name"] = sourceCreateName
		}
		if sourceCreateCDNType != "" {
			body["cdn_type"] = sourceCreateCDNType
		}

		c, err := getClient()
		if err != nil {
			return err
		}
		data, err := c.Post(context.Background(), "v1/image/sources", body)
		if err != nil {
			return err
		}
		return printData("", data)
	},
}

// sourceCreateConfig builds the config object of a source type from the flags. A
// flag that is missing, or that the type does not use, is an error.
func sourceCreateConfig(cmd *cobra.Command, apiType string) (map[string]any, error) {
	keys, ok := sourceConfigs[apiType]
	if !ok {
		return nil, validationError(fmt.Sprintf("source type %q is not supported", sourceCreateType), "use webfolder, aws (or s3), dostorage (or do_spaces) or gcs; create other types in the Gumlet dashboard")
	}
	if sourceCreateNamespace == "" {
		return nil, validationError("--namespace is empty", "")
	}
	sourceConfig := map[string]any{}
	var missing []string
	for _, name := range []string{"origin-url", "bucket", "region", "access-key", "secret-key", "service-account-key-file"} {
		value := cmd.Flags().Lookup(name).Value.String()
		key, used := keys[name]
		switch {
		case used && value == "":
			missing = append(missing, "--"+name)
		case used:
			sourceConfig[key] = value
		case value != "":
			return nil, validationError(fmt.Sprintf("--%s is not used by a source of type %s", name, apiType), "")
		}
	}
	if len(missing) > 0 {
		return nil, validationError(fmt.Sprintf("a source of type %s also needs %s", apiType, strings.Join(missing, ", ")), "")
	}
	if apiType == "gcs" {
		key, err := os.ReadFile(sourceCreateServiceKeyFile)
		if err != nil {
			return nil, fmt.Errorf("read --service-account-key-file: %w", err)
		}
		var object map[string]any
		if json.Unmarshal(key, &object) != nil || len(object) == 0 {
			return nil, validationError(fmt.Sprintf("%s is not the JSON key of a service account", sourceCreateServiceKeyFile), "")
		}
		sourceConfig["service_account_key"] = strings.TrimSpace(string(key))
	}
	return sourceConfig, nil
}

var sourceUpdateCmd = &cobra.Command{
	Use:   "update <source-id>",
	Short: "Update an existing source",
	Long: `Change the origin URL or the name of a source.

--origin-url is for sources of type webfolder: gumlet reads the source first and
refuses other types. When the answer does not show the new value, gumlet says so
and exits 1.

--name is in the request example of the API reference, but not in its list of
fields, and the answers may not show a name. So gumlet can exit 1 even when the
API accepted the new name.

Example:
  gumlet source update abc123 --origin-url https://example.com/images --yes`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		path, err := sourcePath(args[0])
		if err != nil {
			return err
		}
		if sourceCreateName == "" && sourceCreateOriginURL == "" {
			return validationError("nothing to update", "give --origin-url or --name")
		}
		c, err := getClient()
		if err != nil {
			return err
		}

		if !dryRun() {
			if err := requireConfirm(fmt.Sprintf("updating source %s", args[0])); err != nil {
				return err
			}
		}

		body := map[string]any{}
		if sourceCreateName != "" {
			body["name"] = sourceCreateName
		}
		if sourceCreateOriginURL != "" {
			current, err := readSource(c, path)
			if err != nil {
				return fmt.Errorf("source %s was not changed: %w", args[0], err)
			}
			if current.Type != "webfolder" {
				return validationError(fmt.Sprintf("source %s is of type %s: --origin-url is for webfolder sources only", args[0], current.Type), "")
			}
			webfolder := map[string]any{}
			for key, value := range current.Webfolder {
				webfolder[key] = value
			}
			webfolder["base_url"] = sourceCreateOriginURL
			body["type"] = "webfolder"
			body["webfolder"] = webfolder
		}

		data, err := c.Post(context.Background(), path, body)
		if err != nil {
			return err
		}
		if err := printData("", data); err != nil {
			return err
		}
		return confirmSourceUpdate(data, args[0])
	},
}

// imageSource is the part of a source that update needs.
type imageSource struct {
	Name      string         `json:"name"`
	Type      string         `json:"type"`
	Webfolder map[string]any `json:"webfolder"`
}

func readSource(c *client.Client, path string) (*imageSource, error) {
	data, err := c.Get(context.Background(), path, nil)
	if err != nil {
		return nil, fmt.Errorf("read the source: %w", err)
	}
	var source imageSource
	if err := json.Unmarshal(data, &source); err != nil {
		return nil, fmt.Errorf("read the source: %w", err)
	}
	if source.Type == "" {
		return nil, fmt.Errorf("read the source: the answer has no type")
	}
	return &source, nil
}

// confirmSourceUpdate checks that the answer to an update shows the new values:
// the API can accept a field and ignore it.
func confirmSourceUpdate(data json.RawMessage, id string) error {
	var source imageSource
	_ = json.Unmarshal(data, &source) // unreadable: nothing is confirmed
	var unconfirmed []string
	if sourceCreateName != "" && source.Name != sourceCreateName {
		unconfirmed = append(unconfirmed, "name")
	}
	origin, _ := source.Webfolder["base_url"].(string)
	if sourceCreateOriginURL != "" && strings.TrimRight(origin, "/") != strings.TrimRight(sourceCreateOriginURL, "/") {
		unconfirmed = append(unconfirmed, "origin URL")
	}
	if len(unconfirmed) > 0 {
		return &ReportedError{fmt.Sprintf("the API accepted the request, but its answer does not show the new %s: check with gumlet source describe %s", strings.Join(unconfirmed, " and "), id)}
	}
	return nil
}

var sourceDeleteCmd = &cobra.Command{
	Use:   "delete <source-id>",
	Short: "Delete a source",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		path, err := sourcePath(args[0])
		if err != nil {
			return err
		}
		c, err := getClient()
		if err != nil {
			return err
		}
		if dryRun() {
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "--dry-run: would delete source %s, no changes made\n", args[0])
			return nil
		}
		if err := requireConfirm(fmt.Sprintf("deleting source %s", args[0])); err != nil {
			return err
		}
		if err := c.Delete(context.Background(), path); err != nil {
			return err
		}
		if !quietFlag {
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Source %s deleted\n", args[0])
		}
		return nil
	},
}
