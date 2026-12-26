# gumlet

CLI for the [Gumlet](https://www.gumlet.com/) Image CDN API. Manage sources, purge caches, query analytics, and build transform URLs.

## Install

```bash
go install github.com/nicolasacchi/gumlet/cmd/gumlet@latest
```

Or build from source:

```bash
git clone https://github.com/nicolasacchi/gumlet.git
cd gumlet
make install
```

## Quick Start

```bash
# Configure with API key and default subdomain
gumlet config add production --api-key gumlet_xxxx --subdomain example

# Or use environment variable
export GUMLET_API_KEY=gumlet_xxxx

# List image sources
gumlet source list

# Purge a cached image
gumlet cache purge --url https://example.gumlet.io/products/example.jpg -s example --yes

# Build a transform URL (no API call)
gumlet transform url https://example.gumlet.io/img.jpg --width 400 --format webp --quality 80

# Inspect cache status
gumlet transform inspect https://example.gumlet.io/img.jpg?w=400
```

## Authentication

API key resolution order:

1. `--api-key` flag
2. `GUMLET_API_KEY` environment variable
3. `GUMLET_KEY` environment variable
4. Config file (`~/.config/gumlet/config.toml`)

### Multi-Project Config

```toml
default_project = "production"

[projects.production]
api_key = "gumlet_prod_xxxx"
subdomain = "example"

[projects.staging]
api_key = "gumlet_stg_xxxx"
subdomain = "example-staging"
```

Switch projects: `gumlet --project staging source list`

A `--project` that is not in the config file is an error, even when an environment key is set. The environment key still comes first: when it overrides the key of the `--project` you gave, a warning on stderr says so.

## Global Flags

| Flag | Short | Description |
|------|-------|-------------|
| `--api-key` | | Override API key |
| `--project` | | Use named project from config |
| `--subdomain` | `-s` | Override default subdomain |
| `--json` | | Force JSON output (auto-enabled when piped) |
| `--jq` | | Apply gjson path filter to JSON output |
| `--verbose` | `-v` | Print request/response details to stderr |
| `--quiet` | `-q` | Suppress non-error output |
| `--yes` / `--confirm` | | Confirm destructive operations (`source update`, `source delete`, `cache purge`) |
| `--dry-run` | | Print the intended mutation and exit without sending; honoured by every state-changing verb (`source create/update/delete`, `cache purge`) at the client layer, and by `config add/remove/use` (no file is written); reads still run |

## Output

- **TTY** (interactive terminal): human-readable tables
- **Piped** (non-TTY): JSON automatically
- **`--json`**: force JSON in any context
- **`--jq`**: gjson filter (note: uses [gjson syntax](https://github.com/tidwall/gjson), NOT jq)

Examples:
```bash
gumlet source list                          # Table in terminal
gumlet source list --json                   # Force JSON
gumlet source list | jq .                   # Auto-JSON when piped
gumlet source list --jq "#.name"            # gjson filter
gumlet source list --jq '#.{id:id,name:name}'  # Extract fields
```

## Exit Codes

| Code | Meaning |
|------|---------|
| 0 | Success |
| 1 | API or generic error |
| 2 | Auth error (401/403) |
| 3 | Validation (400, 409, 422) |
| 4 | Not found (404) |
| 5 | Rate limited (429) |
| 6 | Write refused — confirmation required (`write_locked`); re-run with `--yes` |

Fleet-canonical table (`clicore/cierrors.ExitCodeFor`). **Changed:** auth was `3`, now `2`; HTTP 409 and 422 now exit `3` (were `1`); a refused flag value (`--batch-size 0`, an empty `--source-id`) exits `3`; other CLI usage errors surface via cobra (exit 1).

Destructive verbs (`source update`, `source delete`, `cache purge`) refuse unless `--yes`/`--confirm`
is passed (exit 6); `--dry-run` previews without sending. Automation must pass `--yes`.

## Commands

### `config` — Configuration Management

```bash
gumlet config add <name> --api-key <key> [--subdomain <sub>]  # Without --subdomain, an existing project keeps its own
gumlet config remove <name>
gumlet config list
gumlet config use <name>          # Set default project
gumlet config current             # Show active project (--project if given)
```

### `source` — Image Source Management

```bash
gumlet source list                                    # List all sources
gumlet source describe <source-id>                    # Source details
gumlet source create --type aws --namespace my-sub \
  --bucket my-bucket --region us-east-1 \
  --access-key AKID --secret-key SECRET               # Create S3 source
gumlet source create --type webfolder --namespace my-web \
  --origin-url https://example.com/images              # Create web source
gumlet source create --type gcs --namespace my-gcs \
  --bucket my-bucket --service-account-key-file key.json  # Create Google Cloud Storage source
gumlet source update <id> --origin-url https://example.com/img --yes  # Change the origin (webfolder only)
gumlet source delete <id> --yes                        # Delete source
```

Source types: `webfolder` (or `web_folder`), `aws` (or `s3`), `dostorage` (or `do_spaces`) and `gcs`. Each needs all of its flags; a missing one, or one that the type does not use, exits 3 before the call. `custom` is gone: the API has no such type. `--namespace` is required and becomes `<namespace>.gumlet.io`.

`source update --origin-url` reads the source first and refuses a type other than `webfolder`. `source update` exits 1 when the answer does not show the new value. Its `--name` is in the request example of the API reference, but not in the list of fields, and the answers may not show a name: the command can exit 1 even when the API accepted it. For `source create`, `--name` and `--cdn-type` are not in the reference, so the API may ignore them.

### `cache` — Cache Purge

```bash
# Single URL
gumlet cache purge --url https://sub.gumlet.io/image.jpg --yes

# Multiple URLs
gumlet cache purge --urls https://sub.gumlet.io/1.jpg,https://sub.gumlet.io/2.jpg --yes

# From file (one URL per line)
gumlet cache purge --file urls.txt --yes

# From stdin
cat urls.txt | gumlet cache purge --stdin --yes

# From the path of an image
gumlet cache purge --path "/products/12345.jpg" -s example --yes

# Dry run (show what would be purged)
gumlet cache purge --dry-run --file urls.txt

# Custom batch size
gumlet cache purge --file urls.txt --batch-size 25 --yes
```

| Flag | Description | Default |
|------|-------------|---------|
| `--url` | Single URL to purge | |
| `--urls` | Comma-separated URLs | |
| `--file` | File with URLs (one per line) | |
| `--stdin` | Read URLs from stdin | |
| `--path` | Path of one image (requires a subdomain) | |
| `--dry-run` | Show the paths without purging | false |
| `--batch-size` | URLs per API call (1 or more) | 50 |

The API takes image paths, so gumlet drops the host and the query parameters of each URL. Write a literal `%` in a path or URL as `%25`. One call covers one source: a `*.gumlet.io` URL of another subdomain than `--subdomain` (or the configured one) exits 3. For URLs on a custom domain, give `--subdomain` with the subdomain of their source. A path that names no image (empty, or made only of slashes, dots and `*`, also when percent-encoded) exits 3, because the same API call can purge a whole source.

`status` is what the API answers. `pending` means that the purge was accepted, not that it is done. An answer without a status counts as failed.

### `analytics` — Usage Analytics

```bash
gumlet analytics bandwidth --source-id <id>                          # Last 24h
gumlet analytics bandwidth --source-id <id> --start 2026-03-01 --end 2026-03-10
gumlet analytics requests --source-id <id>
gumlet analytics summary --source-id <id>                            # Combined overview
gumlet analytics summary                                             # Whole account
```

The API accepts at most 2 months between `--start` and `--end`.

| Flag | Description | Default |
|------|-------------|---------|
| `--source-id` | Source to query | The whole account, with a note on stderr |
| `--start` | Start date (YYYY-MM-DD) | Yesterday |
| `--end` | End date (YYYY-MM-DD) | Today |

### `transform url` — URL Builder (Local)

Build Gumlet transform URLs by appending query parameters. No API call is made.

```bash
gumlet transform url https://sub.gumlet.io/img.jpg --width 400 --format webp
# → https://sub.gumlet.io/img.jpg?format=webp&w=400

gumlet transform url https://sub.gumlet.io/img.jpg --width 800 --quality 80 --crop smart
# → https://sub.gumlet.io/img.jpg?crop=smart&q=80&w=800
```

| Flag | Short | Description |
|------|-------|-------------|
| `--width` | `-w` | Target width |
| `--height` | | Target height |
| `--format` | `-f` | Output format: webp, avif, auto, jpg, png, jxl |
| `--quality` | | Quality 1-100 |
| `--crop` | | Crop mode: smart, center, north, south, east, west |
| `--compress` | | Enable lossy compression |
| `--blur` | | Blur radius |
| `--sharpen` | | Enable sharpening |
| `--mode` | | Resize mode: fit, fill, stretch, pad |

### `transform inspect` — Cache/Format Inspector

Fetch a Gumlet URL and report cache status, format, size, and response time.

```bash
gumlet transform inspect https://sub.gumlet.io/img.jpg?w=400
# Status:    200
# Cache:     HIT
# Format:    image/webp
# Size:      34.2 KB
# Response:  45ms
```

### `version`

```bash
gumlet version           # Human-readable
gumlet version --json    # JSON output
```

## Building

```bash
make build     # → bin/gumlet
make install   # → ~/go/bin/gumlet
make test      # Run all tests
make lint      # Run golangci-lint
make clean     # Remove build artifacts
```

## License

MIT
