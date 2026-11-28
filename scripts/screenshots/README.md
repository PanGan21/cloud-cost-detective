# Screenshots

`capture.mjs` makes the images of the README and the documentation site:

- `docs/assets/screens/<name>-light.png` and `docs/assets/screens/<name>-dark.png` for each screen of the feature tour.
- `docs/assets/demo.gif`: the path from the overview to a finding, its evidence, and its billing records.
- `docs/assets/social-preview.png`: the 1280 × 640 image for the social preview of the GitHub repository.

The script builds no `ccd` program. You give it a build. It starts the build with a new temporary home folder, loads the sample data, and installs the example plugins of `examples/plugins/`. A small fake AI provider on `127.0.0.1` answers the questions of the Ask panel. The script uses no cloud credentials, and it deletes the temporary folder at the end.

## Requirements

- Go, to build the example plugins.
- Node.js 24 or later.
- The Playwright copy of the browser tests, in `e2e/browser/node_modules`.

## Make the images

1. Build `ccd` with the version of the release, so that the Settings screen shows it. Use a folder outside the repository, for example `/tmp`:

   ```sh
   cd web && npm ci && npm run build && cd ..
   go build -ldflags "-X main.version=0.1.0" -o /tmp/ccd ./cmd/ccd
   ```

2. Install the dependencies of the browser tests and of this script:

   ```sh
   (cd e2e/browser && npm ci && npx playwright install chromium)
   (cd scripts/screenshots && npm ci)
   ```

3. Run the script with the path of the build:

   ```sh
   cd scripts/screenshots
   node capture.mjs /tmp/ccd
   ```

The script replaces the images in `docs/assets/`. Examine the changed images before you commit them.

## Notes

- The screenshots have a size of 1440 × 900 with a device scale factor of 2. The script writes them as PNG files with a palette, so that they stay small.
- The screens show the temporary home folder as `/Users/demo`.
- The sample data has fixed dates, so a new run gives the same numbers. Only the dates of "First found" change.
