# Stampy

Stampy turns `app.css` into `app-5d41402abc4b2a76b9719d911017c592.css`,
optionally pre-compresses files with gzip and writes a `.manifest.json` which
maps original paths to digested paths so your web server or CDN can cache
static assets forever. This improves page loads for visitors and saves you $ on
bandwidth.

Run `stampy digest [...]` during your build or deploy step. It has zero runtime
dependencies, works great with no front-end build tool at all but also pairs up
with any build tool by leaving bundling to them while Stampy handles digest
fingerprinting and compression as a final step in your asset pipeline.

*Stampy is a self-contained ~3 MB Go binary, run it directly or copy it into
your Dockerfile (`COPY --from=nickjj/stampy:v0.1.0 [...] `) to start using it
as part of your build process. Installation methods are covered below.*

## 🧬 When to Use Stampy?

Skip Stampy if your web framework already handles digesting like Rails
(Propshaft), Django (collectstatic), Laravel (Vite), Phoenix (digest) or Hugo
(fingerprint).

Stampy fills the void for everything else, especially if you're a fan of using
server rendered templates.

In a world where maybe large frameworks are becoming less popular, Stampy
becomes more important because it works with everything. For example, maybe
you're using some combo of:

- Go (standard library, Templ, etc.)
- Rust (Axum, etc.)
- Python (Flask, FastAPI, etc.)
    - For Flask, I built [Flask-Static-Digest](https://github.com/nickjj/flask-static-digest) and used that in the past but Stampy has replaced it
- Ruby (Sinatra, Roda, etc.)
- Node (Express, etc.)

Those are only a few examples. Stampy isn't tied into a specific language,
framework or template engine.

Also, nothing about Stampy is tied into web apps, it's just the most common use
case. If you have another use case where you want to digest and compress files
in a directory with a manifest, you can use it.

## 💡 How it Works

1. Build or bundle your assets like usual (or skip this step if you don't use a bundler)
2. When you build or deploy your app, Stampy gets run, digests and / or compresses your assets and creates a `.manifest.json` file that maps human filenames like `app.css` into `app-$HASH.css`
3. Add a small template helper (~10–30 lines) to look up human paths through `.manifest.json`
    - We'll go over examples with a few popular tech stacks and even support an optional CDN

Don't sweat step 3. It's all straight forward code and the beauty of this is
you have 100% complete control on how this is implemented while Stampy remains
fully decoupled from your app.

## ✨ Features

- **Content-based MD5 digesting:** `app.css` turns into `app-5d41402abc4b2a76b9719d911017c592.css`
- **Manifest source of truth:** `.manifest.json` maps original paths to digested paths
- **Compression (`--compress gzip`):** Writes maximum-compression `.gz` copies alongside original files so web servers can serve pre-compressed files without wasting CPU cycles at runtime to compress them
- **Filtering (`--include` / `--exclude`):** Supports recursive glob patterns in an intuitive way that's similar to modern CLI tools such as `rg`, `fd` and others
- **12-factor config:** Every configuration flag can optionally fall back to `STAMPY_*` environment variables
- **Safe cleanup (`stampy clean`):** Removes generated files while leaving source files intact
- **Dry run:** Enables quickly previewing what will happen when digesting and cleaning
- **Concurrent & self-contained:** Single ~3 MB static binary across major OSes and architectures
- 🫆 **Written by a human:** 98.6% of this code was hand written, occasionally an LLM was used to help solve language level / logic questions in the same way you'd use a search engine to help find answers

---

**Jump to:** [Usage & Config](#-usage--configuration) · [Generated
Output](#-generated-output) · [Backend Integrations](#-backend-integrations) ·
[CSS, Fonts & SVGs](#-handling-url-references-in-css-fonts-and-svgs) · [Web
Servers](#-web-server-integrations) · [FAQ](#-faq)

---

## ⚡️ Installation

Here's 2 ways to install Stampy:

### Docker

If your application is running in Docker you can add this line to your
`Dockerfile` in whatever build stage you have where you have access to your
assets:

```dockerfile
COPY --from=nickjj/stampy:v0.1.0 /usr/local/bin/stampy /usr/local/bin/stampy
```

We'll go over how to use this in more detail later on.

### Prebuilt binary (Linux, macOS and Windows)

If you're not using Docker, you can run `stampy` on your server directly after
you deploy your code. Download the binary for your OS and CPU architecture from
[GitHub Releases](https://github.com/nickjj/stampy/releases).

1. Download it for your OS:

```sh
# Linux (amd64 and arm64)
curl -fsSL "https://github.com/nickjj/stampy/releases/download/v0.1.0/stampy-linux-$(uname -m)" \
  -o stampy

# macOS (Apple Silicon and Intel)
curl -fsSL "https://github.com/nickjj/stampy/releases/download/v0.1.0/stampy-darwin-$(uname -m)" \
  -o stampy
```

2. Make it executable and put it somewhere on your `PATH`:

```sh
chmod +x stampy && sudo mv stampy /usr/local/bin/
```

You should be able to run `stampy --version` and get the version back.

### Verification

Checksums for all release binaries are available in `checksums.txt` and the
Docker image includes an attached SBOM attestation that you can inspect.

Long story short, if these values match up to what you downloaded you can be
confident you're running the exact, untampered build produced from this
repository's source.

If you have doubts you can always download the source code and compile it
manually. Check the section on contributing to this code base. Thanks to Docker
you don't even need Go installed on your host!

## 🔧 Usage / Configuration

I'm a big believer in having help near where your focus is. The CLI tool itself
provides a bunch of commented examples when you access its help menu. Here's
their exact outputs:

### CLI Help

```sh
stampy --help
```

```sh
Digest and compress files along with creating a manifest file to track them.

Usage: stampy <command> <dirs...> [options]

Commands:
  digest   Generate digested files and manifest
  clean    Delete unreferenced digested files
  version  Print version information

Run 'stampy <command> --help' for command-specific options and examples.
```

#### Digest

```sh
stampy digest --help
```

```sh
Generate digested files and manifest.

Usage:
  stampy digest <dirs...> [options]

Options:
  -c, --compress format        Compression format to generate (supported: gzip; comma-separated or repeated)
  -d, --dry-run[=true|false]   Preview changes without modifying any files
  -e, --exclude pattern        Glob pattern to ignore (comma-separated or repeated)
  -i, --include pattern        Glob pattern to include (comma-separated or repeated)
  -m, --manifest filename      Manifest filename inside the output dir (default ".manifest.json")
  -o, --output directory       Destination directory of digested files (defaults to input dir)
  -q, --quiet[=true|false]     Suppress non-error output

Examples:
  # Digest all files in public/ and write digested files to the same directory.
  stampy digest ./public

  # Same as above but pick a custom output directory.
  stampy digest ./public --output ./dist

  # Same as above and additionally gzip the files.
  stampy digest ./public --compress gzip --output ./dist

  # Preview digesting multiple directories at once without creating any files.
  stampy digest ./public ./admin/public --dry-run

  # Include only CSS and JS files (recursively) but also skip special.css.
  stampy digest ./public --include '*.css,*.js' --exclude 'special.css'

  # Ignore source maps, favicon.ico and everything inside all vendor/ directories.
  stampy digest ./public --exclude '*.map,favicon.ico,vendor/'

  # Skip JSON data files nested under data/ while digesting everything else.
  stampy digest ./public --exclude 'data/**/*.json'

  # Digest all files recursively except root files (good for ignoring robots.txt, favicon.ico, etc.)
  stampy digest ./public --include '*/**/*'
```

#### Clean

```sh
stampy clean --help
```

```sh
Delete unreferenced digested files.

Usage:
  stampy clean <dirs...> [options]

Options:
  -a, --all[=true|false]       Delete all digested files (even if referenced) and the manifest
  -d, --dry-run[=true|false]   Preview changes without modifying any files
  -e, --exclude pattern        Glob pattern to ignore (comma-separated or repeated)
  -i, --include pattern        Glob pattern to include (comma-separated or repeated)
  -m, --manifest filename      Manifest filename inside the output dir (default ".manifest.json")
  -t, --older-than duration    Delete unreferenced files older than duration (e.g. 15m, 1h)
  -q, --quiet[=true|false]     Suppress non-error output

Examples:
  # Delete digested files and their compressed files from public/ that are no
  # longer in .manifest.json, leaving original source files and the manifest
  # file untouched.
  stampy clean ./public

  # The same as above except it also deletes active files in the manifest file,
  # all supported compressed files and the manifest file itself.
  stampy clean ./public --all

  # Only delete unreferenced / stale files that are older than 15 minutes. This
  # is a grace period to avoid race conditions between deploying and cleaning.
  #
  # It's something you can safely run in a daily cron job to clean up old files.
  stampy clean ./public --older-than 15m

  # Clean multiple directories at once and suppress non-error output.
  stampy clean ./public ./admin/public --quiet

  # Clean only CSS and JS digested files while leaving all vendor/ dirs untouched.
  stampy clean ./public --include '*.css,*.js' --exclude 'vendor/'

  # Clean a directory that used a custom manifest filename.
  stampy clean ./public --manifest cache_manifest.json

  # Preview what files would be removed without deleting anything.
  stampy clean ./public --dry-run
```

> [!WARNING]
> `stampy clean` treats the manifest file as an allow list of files to keep and
> deletes any other file on disk matching a digested filename pattern. Make sure
> to `--exclude` user uploads or other unmanaged files if you have digested them
> in the same way as Stampy!


By default `clean` walks each target directory recursively (respecting
`--include` and `--exclude` against each file's original undigested path) and
deletes files matching:

- **Digested files** matching any filename ending in `-<32-hex-chars>.<ext>`
where `.<ext>` is optional and is NOT referenced in the manifest (these are
classified as unreferenced)
- **Compressed files** matching any supported compressor extension such as
  `.gz` whose underlying file is an unreferenced digested file

Passing `--all` changes the above behavior by also deleting referenced digested
files, all supported compressed files and the manifest file itself. Avoid
using `--all` on a live server since deleting referenced (active) assets will
cause 404s to visitors.

If you store user uploads or other unmanaged files inside your output / target
directory that could match those rules, exclude them with `--exclude` and use
`--dry-run` first to preview what will be deleted.

### Filters (`--exclude` and `--include`)

`stampy` follows similar glob conventions to
[`ripgrep`](https://github.com/BurntSushi/ripgrep) and
[`fd`](https://github.com/sharkdp/fd):

- **Patterns without `/` match at any depth:**
    - `--exclude '*.map'` matches `app.css.map` and `admin/app.css.map` (just like `'**/*.map'`)
- **Patterns with `/` match against the full relative path:**
    - `*` matches single directories (`'vendor/*.js'`), while `**`
    is recursive (`'vendor/**/*.js'`)
- **Plain directory names match recursively at any depth:**
    - `vendor` matches any `vendor/` directory at any depth, while
      `vendor/` matches only the top-level `vendor/` directory

| Pattern | What It Matches | Example Matches |
| :--- | :--- | :--- |
| `'*.css'` | Any `.css` file at any depth | `app.css`, `admin/panel.css` |
| `'*.{css,js}'` | Any `.css` or `.js` file at any depth | `app.css`, `js/app.js` |
| `'favicon.ico'` | Any `favicon.ico` file at any depth | `favicon.ico`, `admin/favicon.ico` |
| `'admin/css'` | Everything inside `admin/css/` recursively | `admin/css/app.css`, `admin/css/sub/theme.css` |
| `'vendor'` | Everything inside any `vendor/` directory at any depth | `vendor/lib.js`, `assets/vendor/plugin.js` |
| `'vendor/'` | Everything inside the top-level `vendor/` directory recursively | `vendor/lib.js`, `vendor/nested/deep.js` |
| `'vendor/*.js'` | `.js` files 1 level deep inside `vendor/` | `vendor/lib.js` *(not `vendor/nested/deep.js`)* |
| `'vendor/**/*.js'` | `.js` files at any depth inside `vendor/` | `vendor/lib.js`, `vendor/nested/deep.js` |
| `'*/**/*'` | All files in all sub-directories but skips root level files | `css/app.css`, `images/icons/logo.png` *(not `favicon.ico`)* |

### Environment Variables

These line up with their command line flag names above. If both an environment
variable and flag are defined when calling `stampy`, the CLI flag's value will
win:

| Flag | Environment Variable |
| :--- | :--- |
| `-o, --output` | `STAMPY_OUTPUT` |
| `-m, --manifest` | `STAMPY_MANIFEST` |
| `-i, --include` | `STAMPY_INCLUDE` |
| `-e, --exclude` | `STAMPY_EXCLUDE` |
| `-c, --compress` | `STAMPY_COMPRESS` |
| `-t, --older-than` | `STAMPY_OLDER_THAN` |
| `-d, --dry-run` | `STAMPY_DRY_RUN` |
| `-q, --quiet` | `STAMPY_QUIET` |

Environment variables could be useful because you might want to define them
once in an `.env` file and now your `digest`, `clean` and your application can
read them. It makes it easier to sync common options.

### Dockerfile Multi-Stage Builds

Here's how `stampy` fits into a multi-stage `Dockerfile` so it runs at build
time to digest your assets while `stampy` isn't included in your final runtime
image.

This is meant to help get you going and focuses on stampy, not creating a full
blown end to end example. My
[docker-flask-example](https://github.com/nickjj/docker-flask-example) and
[docker-node-example](https://github.com/nickjj/docker-node-example) starter
apps have fully working examples which even limits `stampy` to only run when
building the app in production mode:

```dockerfile
FROM node:26.15.1-trixie-slim AS assets

WORKDIR /app/assets

COPY assets/package.json assets/*yarn* ./
RUN yarn install

# This installs stampy so you can run it in this build stage.
COPY --from=nickjj/stampy:v0.1.0 /usr/local/bin/stampy /usr/local/bin/stampy

COPY . ..

# This example expects ./public to exist in your repo and is the output target
# for the digest command. Adjust this as needed.
RUN yarn build && stampy digest --compress gzip /app/public

###############################################################################

# Use a base image that makes sense for your tech stack.
FROM scratch AS app

WORKDIR /app

# At this point the public directory has your digested assets from the assets
# stage and stampy itself is not installed.
COPY --from=assets /app/public /app/public

COPY . .
```

## 📦 Generated Output

Here is a quick before and after tree view plus `.manifest.json` file generated
from:

- `css/app.css`:
    - `body {\n  background-color: #ffffff;\n}\n`
        - MD5 hash: `0ffd4d79247b06344bba5ce29177ccf8`
- `js/app.js`:
    - `console.log("Hello world!");\n`
        - MD5 hash: `50c5181cc2b84aeef526adee7c126778`
- `images/logo.png`:
    - 1x1 transparent PNG
        - MD5 hash: `93ca32a536da1698ea979f183679af29`

### Before running `stampy`

```text
public/
├── css/
│   └── app.css
├── images/
│   └── logo.png
└── js/
    └── app.js
```

### After running `stampy digest --compress gzip ./public`

```text
public/
├── .manifest.json
├── css/
│   ├── app-0ffd4d79247b06344bba5ce29177ccf8.css
│   ├── app-0ffd4d79247b06344bba5ce29177ccf8.css.gz
│   ├── app.css
│   └── app.css.gz
├── images/
│   ├── logo-93ca32a536da1698ea979f183679af29.png
│   ├── logo-93ca32a536da1698ea979f183679af29.png.gz
│   ├── logo.png
│   └── logo.png.gz
└── js/
    ├── app-50c5181cc2b84aeef526adee7c126778.js
    ├── app-50c5181cc2b84aeef526adee7c126778.js.gz
    ├── app.js
    └── app.js.gz
```

### Generated `public/.manifest.json`

```json
{
  "css/app.css": "css/app-0ffd4d79247b06344bba5ce29177ccf8.css",
  "images/logo.png": "images/logo-93ca32a536da1698ea979f183679af29.png",
  "js/app.js": "js/app-50c5181cc2b84aeef526adee7c126778.js"
}
```

### Cleaning

#### `stampy clean ./public` (default)

Nothing would change because every digested file above is still referenced in
`.manifest.json`:

```text
public/
├── .manifest.json
├── css/
│   ├── app-0ffd4d79247b06344bba5ce29177ccf8.css
│   ├── app-0ffd4d79247b06344bba5ce29177ccf8.css.gz
│   ├── app.css
│   └── app.css.gz
├── images/
│   ├── logo-93ca32a536da1698ea979f183679af29.png
│   ├── logo-93ca32a536da1698ea979f183679af29.png.gz
│   ├── logo.png
│   └── logo.png.gz
└── js/
    ├── app-50c5181cc2b84aeef526adee7c126778.js
    ├── app-50c5181cc2b84aeef526adee7c126778.js.gz
    ├── app.js
    └── app.js.gz
```

#### `stampy clean --all ./public`

You'd end up back to your original state which could be useful in development
if you're testing:

```text
public/
├── css/
│   └── app.css
├── images/
│   └── logo.png
└── js/
    └── app.js
```

## 🔌 Backend Integrations

Since `.manifest.json` is a flat JSON map of logical paths to digested paths,
wiring up an `asset_url` template helper takes ~20 lines of code in any
language. Every example below is production-ready and shares the same design:

- **Efficient startup and reading:** `.manifest.json` is parsed once when your
app boots (and safely ignored if missing in development), so each template call
is an in-memory map lookup
- **Optional CDN support:** Reads `APP_ASSET_URL` from an env var (e.g.
`https://cdn.example.com`) so you can serve assets from a CDN if desired
- **What to adjust for your app:** Each example expects your digested assets to
live in `./public` in the root of your repo and inlines setup into a single
file, adjust the asset directory path and move the helper into its own module to
match your project's layout

I'm sure you can figure out how to use these snippets in your application!

### `.gitignore`

This applies to all examples:

**If you're using a front-end build tool** like `esbuild` or `tailwindcss` or
**you're using the `--output` flag**, you're likely already committing your
source files in `assets/` and git ignoring your digested output directory (for
example, `public/*` with `!public/.keep`). In that setup, **you don't need any
extra rules for Stampy**.

**If you're skipping a front-end build tool or running `stampy digest` where
your input and output directories are the same**, then add these 3 rules to
`.gitignore` so generated files aren't committed. You'll generate them during
deploy or inside your `Dockerfile`:

```gitignore
.manifest.json

*.gz

# .gitignore globs don't support {32} syntax so [0-9a-f] must be repeated 32 times.
*-[0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f].*
```

The same rule applies to `.dockerignore`, adjust yours as needed.

### Go (Standard Library / Templ)

Both `html/template` and `templ` can use the same `newAssetURL` function:

```go
package main

import (
  "encoding/json"
  "os"
  "path/filepath"
  "strings"
)

func newAssetURL(publicDir string) func(string) string {
  baseURL := strings.TrimRight(os.Getenv("APP_ASSET_URL"), "/")
  manifest := map[string]string{}

  // Allow the manifest to not exist which is common in development.
  if data, err := os.ReadFile(filepath.Join(publicDir, ".manifest.json")); err == nil {
    if err := json.Unmarshal(data, &manifest); err != nil {
      panic(err)
    }
  }

  return func(filename string) string {
    filename = strings.TrimLeft(filename, "/")

    digested, ok := manifest[filename]
    if !ok {
      digested = filename
    }

    url := "/" + digested
    if baseURL != "" {
      url = baseURL + url
    }

    return url
  }
}
```

#### With `html/template`

Parse your templates once at startup with `assetURL` registered, then execute
them in your handler:

```go
func main() {
  tmpl := template.Must(template.New("").Funcs(template.FuncMap{
    "assetURL": newAssetURL("public"),
  }).ParseGlob("views/*.html"))

  http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
    if err := tmpl.ExecuteTemplate(w, "index.html", nil); err != nil {
      http.Error(w, err.Error(), http.StatusInternalServerError)
    }
  })
}
```

```html
<link rel="stylesheet" href="{{ assetURL "css/app.css" }}">
<img src="{{ assetURL "images/logo.png" }}" width="480" height="188" alt="Logo" />
```

#### With `templ`

Unlike `html/template`, `templ` templates are Go functions so define
`AssetURL` once in your `views` package instead of passing it to every
component. Return `templ.SafeURL` (`return templ.SafeURL(url)`) to bypass
runtime URL sanitization since your asset URLs are trusted:

```go
// views/assets.go
var AssetURL func(string) templ.SafeURL = newAssetURL("public")
```

```go
// views/index.templ
templ Index() {
  <link rel="stylesheet" href={ AssetURL("css/app.css") }/>
  <img src={ AssetURL("images/logo.png") } width="480" height="188" alt="Logo"/>
}
```

### Rust (Axum)

I'm not a Rust developer so I don't know what the ecosystem really looks like.
I know the original creator of Flask created
[MiniJinja](https://github.com/mitsuhiko/minijinja) so this example uses that.

For reference I don't have any paid LLMs or really use AI / agents. This is an
exception. I figured including AI slop where I did my best to hand tune it with
no Rust experience is better than having no example. I did at least run it and
it did render the expected HTML!

```rust
use std::collections::HashMap;
use std::env;
use std::fs;
use std::io::ErrorKind;
use std::path::Path;

use axum::extract::State;
use axum::response::{Html, IntoResponse};
use axum::routing::get;
use axum::Router;
use minijinja::value::Value;
use minijinja::{path_loader, Environment};
use tower_http::services::ServeDir;

fn new_asset_url(public_dir: &str) -> impl Fn(&str) -> Value + Send + Sync + 'static {
    let base_url = env::var("APP_ASSET_URL")
        .unwrap_or_default()
        .trim_end_matches('/')
        .to_string();

    // Allow the manifest to not exist which is common in development.
    let manifest_path = Path::new(public_dir).join(".manifest.json");
    let manifest: HashMap<String, String> = match fs::read_to_string(manifest_path) {
        Ok(data) => serde_json::from_str(&data).expect("invalid .manifest.json"),
        Err(err) if err.kind() == ErrorKind::NotFound => HashMap::new(),
        Err(err) => panic!("failed to read .manifest.json: {err}"),
    };

    move |filename: &str| {
        let filename = filename.trim_start_matches('/');
        let digested = manifest.get(filename).map_or(filename, String::as_str);

        let url = if base_url.is_empty() {
            format!("/{digested}")
        } else {
            format!("{base_url}/{digested}")
        };

        Value::from_safe_string(url)
    }
}

async fn index(State(env): State<Environment<'static>>) -> impl IntoResponse {
    let tmpl = env.get_template("index.html").unwrap();

    Html(tmpl.render(()).unwrap())
}

#[tokio::main]
async fn main() {
    let mut env = Environment::new();
    env.set_loader(path_loader("views"));
    env.add_function("asset_url", new_asset_url("public"));

    let app = Router::new()
        .route("/", get(index))
        .with_state(env)
        .fallback_service(ServeDir::new("public"));

    let listener = tokio::net::TcpListener::bind("0.0.0.0:3000").await.unwrap();
    axum::serve(listener, app).await.unwrap();
}
```

Usage example with MiniJinja:

```html
<link rel="stylesheet" href="{{ asset_url('css/app.css') }}">
<img src="{{ asset_url('images/logo.png') }}" width="480" height="188" alt="Logo" />
```

### Python (Flask)

I've chosen to use `static_url_for` instead of `asset_url` for this example
because Flask includes `url_for` and instead of monkey patching it, we define
our own function that follows the same call signature as `url_for` and even
calls it under the hood.

It also means you can do a find / replace on `url_for('static'` with
`static_url_for('static'` in your code base to start using this helper. Replace
single with double quotes or "static" as needed.

```py
import json
import os
from pathlib import Path

from flask import Flask, url_for


def register_static_url_for(app):
    if not app.static_folder:
        return

    asset_url = os.getenv("APP_ASSET_URL", "").rstrip("/")
    manifest = {}

    # Allow the manifest to not exist which is common in development.
    try:
        manifest_path = Path(app.static_folder) / ".manifest.json"
        manifest = json.loads(manifest_path.read_text(encoding="utf-8"))
    except FileNotFoundError:
        pass

    def static_url_for(endpoint, **values):
        filename = values["filename"].lstrip("/")
        values["filename"] = manifest.get(filename, filename)
        url = url_for(endpoint, **values)

        return f"{asset_url}/{url.lstrip('/')}" if asset_url else url

    app.add_template_global(static_url_for)


def create_app():
    app = Flask(__name__, static_folder="../public", static_url_path="")

    register_static_url_for(app)

    return app
```

Usage example with Jinja2:

```html
<link rel="stylesheet" href="{{ static_url_for('static', filename='css/app.css') }}">
<img src="{{ static_url_for('static', filename='images/logo.png') }}" width="480" height="188" alt="Flask logo" />
```

A working example can be found here: <https://github.com/nickjj/docker-flask-example>

### Ruby (Sinatra / Roda)

Both frameworks can use the same `AssetHelper` module:

```ruby
# app.rb
require "json"

module AssetHelper
  PUBLIC_DIR = File.expand_path("public")
  ASSET_URL = ENV.fetch("APP_ASSET_URL", "").delete_suffix("/")

  MANIFEST = begin
    path = File.join(PUBLIC_DIR, ".manifest.json")
    File.exist?(path) ? JSON.parse(File.read(path)) : {}
  end

  def asset_url(filename)
    filename = filename.delete_prefix("/")
    digested = MANIFEST.fetch(filename, filename)

    ASSET_URL.empty? ? "/#{digested}" : "#{ASSET_URL}/#{digested}"
  end
end

# Sinatra:
class App < Sinatra::Base
  helpers AssetHelper
end

# Roda:
class App < Roda
  plugin :render

  include AssetHelper
end
```

Usage example with ERB, feel free to replace this with your template engine of
choice:

```html
<link rel="stylesheet" href="<%= asset_url('css/app.css') %>">
<img src="<%= asset_url('images/logo.png') %>" width="480" height="188" alt="Logo" />
```

### Node (Express)

This works the same no matter which template engine you use since Express
abstracts that for you:

```js
const fs = require('fs');
const path = require('path');
const express = require('express');

function createAssetUrl(publicDir) {
  const baseUrl = (process.env.APP_ASSET_URL || '').replace(/\/+$/, '');
  let manifest = {};

  // Allow the manifest to not exist which is common in development.
  try {
    const manifestPath = path.join(publicDir, '.manifest.json');
    manifest = JSON.parse(fs.readFileSync(manifestPath));
  } catch (err) {
    if (err.code !== 'ENOENT') throw err;
  }

  return (filename) => {
    const normalizedName = filename.replace(/^\/+/, '');
    const digested = manifest[normalizedName] || normalizedName;

    return baseUrl ? `${baseUrl}/${digested}` : `/${digested}`;
  };
}

const app = express();
const publicDir = path.resolve('public');

app.locals.assetUrl = createAssetUrl(publicDir);
app.use(express.static(publicDir));
```

Usage example with EJS, feel free to replace this with your template engine of
choice:

```html
<link rel="stylesheet" href="<%= assetUrl('css/app.css') %>">
<img src="<%= assetUrl('images/logo.png') %>" width="480" height="188" alt="Logo" />
```

A working example can be found here: <https://github.com/nickjj/docker-node-example>

## 🎨 Handling `url()` References in CSS, Fonts and SVGs

Stampy only digests files on disk and writes `.manifest.json`. It doesn't parse
or rewrite `url()` references inside CSS or SVGs. Here's how to handle the most
common cases. These solutions will work no matter how you're configuring your
CSS. It could be vanilla, TailwindCSS, Bootstrap or whatever you prefer.

### Background Images

For hero or content images, prefer a standard `<img>` tag with `object-fit:
cover` so browsers can preload it and use the server rendered `asset_url()`
helper directly in your HTML template.

For decorative or repeating backgrounds like a subtle pattern or texture,
resolve the URL in your HTML template and pass it to CSS with a variable:

```html
<section class="fancy-pattern" style="--bg-image: url('<%= asset_url("images/fancy-pattern.png") %>')">
```

```css
.fancy-pattern {
  background-image: var(--bg-image);
  background-repeat: repeat;
  background-size: 64px 64px;
}
```

### Fonts

Declare `@font-face` inside a `<style>` tag in your HTML layout:

```html
<style>
  @font-face {
    font-family: "Inter";
    src: url("<%= asset_url("fonts/inter.woff2") %>") format("woff2");
    font-weight: 100 900;
    font-display: swap;
  }
</style>
```

The above approach is a best practice because it lets you optionally add this
to preload it so browsers don't have to wait to parse your CSS before it
renders your font:

```html
<link rel="preload" href="<%= asset_url("fonts/inter.woff2") %>" as="font" type="font/woff2" crossorigin />
```

### SVGs

There's a few ways to load an SVG, let's cover the basics and prove we can
solve loading SVGs cleanly too.

#### Inlined into your HTML

There's nothing to think about here, it'll "just work" and aligns nicely with
being able to set classes and other attributes. If your web server is
configured to gzip HTML responses a lot of this duplication goes away since
long repeated strings will get compressed to a few characters:

```html
<svg class="w-4 h-4" xmlns="http://w3.org/2000/svg" fill="none" viewBox="0 0 24 24" stroke-width="1.5" stroke="currentColor" aria-hidden="true">
  <path stroke-linecap="round" stroke-linejoin="round" d="M13.5 4.5 21 12m0 0-7.5 7.5M21 12H3" />
</svg>
```

You can also use server rendered components or partials to give them names so
you know the above is an arrow that points to the right.

#### Standard img tag

This works like any other image so there's nothing to think about here too:

```html
<img src="<%= asset_url("images/logo.svg") %>" width="200" height="50" alt="Logo" />
```

#### CSS

For larger SVGs or certain types of designs, this becomes similar to the
approach we described above for background images. You can render your element
server side and use a CSS variable:

```html
<button type="button" class="btn-next" style="--icon-url: url('<%= asset_url("images/arrow.svg") %>')">
  Next
</button>
```

For smaller SVGs you can continue to do the above or configure your front-end
build tool to auto-convert SVGs into `data:image/svg+xml` so they become part
of your CSS which Stampy will happily digest.

## 🌐 Web Server Integrations

The final piece of the puzzle is configuring your web server to set long lived
cache headers and serve pre-compressed assets so it doesn't need to gzip files
at runtime which is CPU heavy.

In all examples, we're focusing on the location block related to gzipping
files. Only the bare minimum is included around that to show how it pieces
together with your config. Your main config can still gzip non-assets on demand
as you see fit.

In all examples, we match on a regex for the 32-character hash followed by a
required file extension so non-digested files aren't cached forever and routes
without an extension aren't mistaken for static assets.

*The above pattern is only a suggestion, you can certainly use a regex like
`^/(css|js|images|fonts)/` or even `^/assets/` if you know all assets within
those paths are always digested. I wanted to keep this example general purpose
and I don't know your app's asset URL patterns!*

### nginx

```nginx
# /etc/nginx/sites-enabled/example.com.conf
server {
  server_name example.com;

  root /srv/example/public;

  location ~ "-[0-9a-f]{32}\.[^/]+$" {
      add_header Cache-Control "public, max-age=31536000, immutable";

      gzip_static on;
      gzip_vary on;

      try_files $uri =404;
  }
}
```

### Caddy

```caddyfile
# /etc/caddy/Caddyfile
example.com {
    root * /srv/example/public

    @digested path_regexp -[0-9a-f]{32}\.[^/]+$
    handle @digested {
        header Cache-Control "public, max-age=31536000, immutable"

        file_server {
            precompressed gzip
        }
    }
}
```

## 🤝 Feedback and code contributions

There is a pretty extensive test suite and GitHub Actions runs it on every PR
commit to test things. You're more than welcome to offer suggestions and
improvements.

If you want to use AI or agents to help that's ok but there's an expectation
that you understand the code you're submitting. Life is too short to wade
through large PR descriptions and code diffs generated by LLMs.

After cloning this repo you can run `./run go run . --help` to run it locally.
If you have Go installed, it will use that, otherwise it will run all commands
in Docker so your host doesn't need Go. You can run `./run help` to get a list
of commands on how to develop / build / test it locally.

## 🍀 Donations

GitHub Sponsors is available in the side bar of this repo.

I'm not expecting anything. I'm doing this because I enjoy it but if this tool
helps save you time or saves you money on bandwidth, tips would be greatly
appreciated!

## 👀 Who am I and can you trust me?

Good question, I would be asking the same thing. The code is available to look
at. You're more than welcome to audit it. Nothing phones home or anything crazy
like that.

I'm just a dude on the internet who has been building and deploying web apps
for 20+ years. I [blog](https://nickjanetakis.com/blog) and create [YouTube
videos](https://www.youtube.com/c/nickjanetakis) about everything I've learned
along the way and have a bunch of other [open source
projects](https://github.com/nickjj?tab=repositories) that I've maintained for
well over 10+ years.

## ❔ FAQ

### What about development vs production and performance implications?

In development nothing changes, you don't need to run Stampy and all of the
example backend integrations handle the case where the manifest file doesn't
exist.

For production builds, Stampy runs very quickly. We're talking microseconds to
milliseconds to digest a single file, even with maximum gzip compression. Even
if you had hundreds of assets to digest, it'll likely finish in less than 1
second. This only happens once at build time too.

For production runtime performance, the template helpers are doing an in memory
dictionary lookup. It's not going to add any perceivable performance issues.

Even if your manifest file has thousands of assets, dictionaries are almost
always O(1). We're talking ~10 nanoseconds to do a lookup. To put that into
perspective, 10 nanoseconds is like climbing 1 stair while a 50ms page response
is climbing 5 million stairs into outer space.

In other words, this tool is not going to negatively impact the performance
of your web application. If anything it's going to speed it up and save you
money on hosting.

### Why bother compressing your assets here instead of with nginx?

You would still be using nginx's gzip features, but now instead of nginx having
to compress your files on the fly at runtime you can configure nginx to use
pre-made compressed files.

This way you can benefit from having maximum compression without having nginx
waste precious CPU cycles compressing files. This gives you the best of both
worlds -- the highest compression ratio with no noticeable runtime performance
penalty.

### How do you use Stampy with Webpack, esbuild or another build tool?

It works out of the box with no extra configuration or plugins needed for your
build tool of choice.

Typically build tool workflows look like this:

1. You configure X with your source (input) assets directory
2. You configure X with your destination (output) assets directory
3. X processes your files in the source directory and copies them to the
  destination directory
4. Your app or web server is configured to serve assets from that destination
   directory

For example, your source directory might be `assets/` and the destination might
be `public/`. This is what I do in my projects personally. Stampy fits in after
step 3. Point it to digest your destination directory.

### What about digesting user uploads?

Stampy and other digesting tools happen at build time, not runtime. The good
news is you can digest them within your application on demand without Stampy.

For example, a user avatar gets uploaded through your site. You have full
control over the filename. You can hash the file and append `-$HASH` to the
filename, then save this value in your database. You can also choose to gzip it
at max compression too.

Now user uploads follow the same digesting pattern as Stampy. Your web
server configuration works the same too, there's nothing to change. You get the
best of both worlds.

Most languages can do the hash and gzip compression in a few lines of code.

Just remember to pass `--exclude "uploads/"` if you ever run `stampy clean` on
a shared directory containing user uploads digested in the same format.

### How do you safely clean up old digested files?

If you keep digesting your assets over time and they change, new files will get
created indefinitely. The manifest only includes the latest files but old files
on disk will accumulate unless you prune them.

Treat cleanup as an out-of-band step that you would run on your server in a
scheduled cron job:

```sh
# Excluding uploads to be safe in case you copy / paste this, adjust as needed!
stampy clean --older-than 15m --exclude "uploads/" /srv/example/public
```

The above would delete unreferenced digested files that are older than 15
minutes to avoid an edge case where the cron job runs exactly when you deploy a
new version of your app. The 15 minute grace period protects against deleting
assets that could be used to serve a request during that split second to avoid
404s. The old set of assets will get cleaned on the next cron job run.

Also, if you're using Docker on your host already and don't want to install
`stampy` directly you can absolutely run it in a container, just make sure you
volume mount your assets and adjust the clean path to be based on the volume
mount in the container. Here's an example:

```sh
docker container run --rm -v "/srv/example/public:/public" \
  nickjj/stampy:v0.1.0 clean --older-than 15m --exclude "uploads/" /public
```

Use `--dry-run` when testing and when you're ready you can put it into a daily
cron job or systemd timer:

```sh
# /etc/cron.d/clean-old-assets (prebuilt binary)
0 7 * * * deploy /usr/local/bin/stampy clean --quiet --older-than 15m --exclude "uploads/" /srv/example/public

# /etc/cron.d/clean-old-assets (Docker)
0 7 * * * deploy /usr/bin/docker container run --rm -v "/srv/example/public:/public" nickjj/stampy:v0.1.0 clean --quiet --older-than 15m --exclude "uploads/" /public
```

## 🚀 Learn More About Deploying Web Apps

Even with modern tools and AI, deploying a web app has a ton of variables,
edge cases and foot guns. I've been helping folks and businesses build and
deploy web apps for 20+ years.

I'm available for freelance and contract work. Whether you want a review of
your deployment setup or hands-on help implementing it, feel free to email me
at <nick.janetakis@gmail.com>.
