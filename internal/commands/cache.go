package commands

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path"
	"strings"

	"github.com/nicolasacchi/gumlet/internal/client"
	"github.com/spf13/cobra"
)

var (
	cacheURL       string
	cacheURLs      string
	cacheFile      string
	cacheStdin     bool
	cachePath      string
	cacheBatchSize int
)

type PurgeResult struct {
	URL    string `json:"url"`
	Path   string `json:"path"`
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

func init() {
	rootCmd.AddCommand(cacheCmd)
	cacheCmd.AddCommand(cachePurgeCmd)

	cachePurgeCmd.Flags().StringVar(&cacheURL, "url", "", "Single URL to purge")
	cachePurgeCmd.Flags().StringVar(&cacheURLs, "urls", "", "Comma-separated URLs to purge")
	cachePurgeCmd.Flags().StringVar(&cacheFile, "file", "", "File with URLs to purge (one per line)")
	cachePurgeCmd.Flags().BoolVar(&cacheStdin, "stdin", false, "Read URLs from stdin (one per line)")
	cachePurgeCmd.Flags().StringVar(&cachePath, "path", "", "Image path to purge, such as /products/1.jpg (requires a subdomain)")
	cachePurgeCmd.Flags().IntVar(&cacheBatchSize, "batch-size", 50, "URLs per API call")
	// --dry-run is the root persistent flag (see confirm.go); no local shadow.
}

var cacheCmd = &cobra.Command{
	Use:   "cache",
	Short: "Cache management operations",
}

var cachePurgeCmd = &cobra.Command{
	Use:   "purge",
	Short: "Purge cached images",
	Long: `Ask Gumlet to purge images from its cache. The API takes the path of each image,
without the query parameters; --dry-run shows the paths.

One call covers one source: --subdomain, or the subdomain of the URLs. A
*.gumlet.io URL of another subdomain is refused. For URLs on a custom domain,
give --subdomain with the subdomain of their source.

The same API call can purge a whole source, so a path that names no image is
refused: empty, or made only of slashes, dots and *.

The status is the one that the API answers. "pending" means that the purge was
accepted, not that it is done.

Examples:
  gumlet cache purge --url https://mysub.gumlet.io/image.jpg --yes
  gumlet cache purge --urls https://a.gumlet.io/1.jpg,https://a.gumlet.io/2.jpg --yes
  gumlet cache purge --file urls.txt --dry-run
  cat urls.txt | gumlet cache purge --stdin --yes
  gumlet cache purge --path "/products/12345.jpg" -s mysub --yes`,
	RunE: func(cmd *cobra.Command, args []string) error {
		// Checked before anything else: a batch of zero URLs would never end.
		if cacheBatchSize < 1 {
			return validationError(fmt.Sprintf("--batch-size must be 1 or more, got %d", cacheBatchSize), "")
		}
		subdomain, err := getSubdomain()
		if err != nil {
			return err
		}

		urls, err := collectURLs(cacheURL, cacheURLs, cacheFile, cacheStdin, cachePath, subdomain)
		if err != nil {
			return err
		}

		if len(urls) == 0 {
			return fmt.Errorf("no URLs provided — use --url, --urls, --file, --stdin, or --path")
		}

		subdomain, images, err := purgeImages(urls, subdomain, subdomainFlag != "")
		if err != nil {
			return err
		}

		if dryRun() {
			if isJSONMode() {
				data, _ := json.Marshal(withStatus(images, "dry-run", ""))
				return printData("cache.purge", data)
			}
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Would purge %d image path(s) of %s.gumlet.io:\n", len(images), subdomain)
			for _, img := range images {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), "  "+img.Path)
			}
			return nil
		}

		// A real purge evicts CDN cache irreversibly — require explicit intent.
		// (--dry-run above already previews without sending.)
		if err := requireConfirm(fmt.Sprintf("purging %d image path(s) of %s.gumlet.io", len(images), subdomain)); err != nil {
			return err
		}

		c, err := getClient()
		if err != nil {
			return err
		}

		results, err := batchPurge(context.Background(), c, subdomain, images, cacheBatchSize)
		if err != nil {
			return err
		}

		data, _ := json.Marshal(results)
		if err := printData("cache.purge", data); err != nil {
			return err
		}

		// Count failures
		failures := 0
		for _, r := range results {
			if r.Status == "failed" {
				failures++
			}
		}
		if failures > 0 {
			return &ReportedError{fmt.Sprintf("%d of %d URLs failed to purge", failures, len(results))}
		}
		return nil
	},
}

func collectURLs(single, urls, file string, stdin bool, path, subdomain string) ([]string, error) {
	seen := make(map[string]bool)
	var result []string

	add := func(u string) {
		u = strings.TrimSpace(u)
		if u == "" || seen[u] {
			return
		}
		seen[u] = true
		result = append(result, u)
	}

	if single != "" {
		add(single)
	}

	if urls != "" {
		for _, u := range strings.Split(urls, ",") {
			add(u)
		}
	}

	if file != "" {
		f, err := os.Open(file)
		if err != nil {
			return nil, fmt.Errorf("open file %s: %w", file, err)
		}
		defer func() { _ = f.Close() }()
		scanner := bufio.NewScanner(f)
		for scanner.Scan() {
			add(scanner.Text())
		}
		if err := scanner.Err(); err != nil {
			return nil, fmt.Errorf("read file %s: %w", file, err)
		}
	}

	if stdin {
		scanner := bufio.NewScanner(os.Stdin)
		for scanner.Scan() {
			add(scanner.Text())
		}
		if err := scanner.Err(); err != nil {
			return nil, fmt.Errorf("read stdin: %w", err)
		}
	}

	if path != "" {
		if subdomain == "" {
			return nil, fmt.Errorf("--subdomain is required when using --path")
		}
		if strings.Contains(path, "://") {
			return nil, validationError("--path takes the path of an image, not a URL", "use --url")
		}
		add(fmt.Sprintf("https://%s.gumlet.io/%s", subdomain, strings.TrimPrefix(path, "/")))
	}

	return result, nil
}

// purgeImages turns the URLs into the image paths that the API takes, and finds
// the subdomain when none is set. It refuses a URL that does not belong to the
// subdomain, and one whose path names no image: the API can also purge a whole
// source, and this command must not ask for that. explicit says that the subdomain comes from the
// flag, and so that a URL on another host is on a custom domain of that source.
func purgeImages(urls []string, subdomain string, explicit bool) (string, []PurgeResult, error) {
	images := make([]PurgeResult, 0, len(urls))
	for _, raw := range urls {
		u, err := url.Parse(raw)
		var badEscape url.EscapeError
		if errors.As(err, &badEscape) {
			return "", nil, validationError(fmt.Sprintf("%q has a %% that starts no escape", raw), "write a literal % as %25")
		}
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			return "", nil, validationError(fmt.Sprintf("%q is not an http(s) URL", raw), "use --path for a path")
		}
		switch sub := extractSubdomain(raw); {
		case sub == "" && !explicit:
			return "", nil, validationError(fmt.Sprintf("%s is not on gumlet.io", raw), "for a custom domain, give --subdomain with the subdomain of its source")
		case sub != "" && subdomain == "":
			subdomain = sub
		case sub != "" && !strings.EqualFold(sub, subdomain):
			return "", nil, validationError(fmt.Sprintf("%s does not belong to %s.gumlet.io", raw, subdomain), "one call purges images of one subdomain; use --subdomain "+sub+" for this one")
		}
		path := strings.TrimPrefix(u.EscapedPath(), "/")
		if !namesImage(u.Path) {
			return "", nil, validationError(fmt.Sprintf("%s has no image path", raw), "purging a whole source is not supported")
		}
		images = append(images, PurgeResult{URL: raw, Path: path})
	}
	return subdomain, images, nil
}

// namesImage says if a decoded path has more than slashes, "." and ".." segments,
// and wildcards: the API does not say how it reads those, and could take them for
// the whole source.
func namesImage(decoded string) bool {
	return strings.Trim(path.Clean("/"+decoded), "/.* ") != ""
}

// withStatus returns a copy of images with this status and error.
func withStatus(images []PurgeResult, status, errText string) []PurgeResult {
	out := make([]PurgeResult, len(images))
	for i, img := range images {
		img.Status, img.Error = status, errText
		out[i] = img
	}
	return out
}

func batchPurge(ctx context.Context, c *client.Client, subdomain string, images []PurgeResult, batchSize int) ([]PurgeResult, error) {
	var allResults []PurgeResult

	for i := 0; i < len(images); i += batchSize {
		batch := images[i:min(i+batchSize, len(images))]
		paths := make([]string, len(batch))
		for j, img := range batch {
			paths[j] = img.Path
		}

		// Deprecated in favour of v1/image/purge/{source_id}, which needs the id.
		data, err := c.Post(ctx, "v1/purge/"+url.PathEscape(subdomain), map[string]any{"paths": paths})
		if err != nil {
			var dre *client.DryRunError
			if errors.As(err, &dre) {
				return nil, err
			}
			// Mark all images in this batch as failed
			allResults = append(allResults, withStatus(batch, "failed", err.Error())...)
			continue
		}

		var answer struct {
			Status string `json:"status"`
		}
		if err := json.Unmarshal(data, &answer); err != nil || answer.Status == "" {
			allResults = append(allResults, withStatus(batch, "failed", "the API answered without a status: the purge is not confirmed")...)
			continue
		}
		allResults = append(allResults, withStatus(batch, answer.Status, "")...)
	}

	return allResults, nil
}

// extractSubdomain returns sub for a URL on sub.gumlet.io, and "" for others.
func extractSubdomain(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	sub, ok := strings.CutSuffix(strings.ToLower(u.Hostname()), ".gumlet.io")
	if !ok {
		return ""
	}
	return sub
}
