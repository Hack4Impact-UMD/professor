<picture>
  <source media="(prefers-color-scheme: dark)" srcset="assets/banner-dark.svg">
  <img src="assets/banner-light.svg" alt="Hack4Impact-UMD | Professor" width="450">
</picture>

---

A flexible, secure, and performant autograder for technical assessments. Professor runs sandboxed tests against assessment submissions and reports results to Firestore (when run as a grading worker) or the terminal (when run locally). If you are a new maintainer, make sure to read the [Maintenance](#maintenance) section below.

Professor is integrated as a grading worker for the [Hack4Impact-UMD Application Portal](https://apply.umd.hack4impact.org).

## Sandboxing

Professor uses sandboxes to securely execute untrusted assessment code. When run in GCP Cloud Run, professor uses [Cloud Run Sandboxes](https://docs.cloud.google.com/run/docs/configuring/services/sandboxes) for installing dependencies, building assessments, and running tests. When run locally, professor uses a docker container running on your machine. In both cases, the sandboxes limit file system and network access for greater security when executing assessment code. A sandbox can only read and write to parts of its own working directory depending on the current grading step. For example, build and test steps can't write to the cloned test repo.

Each grading job uses three sandboxes: **fetch** (install, with network egress), **build** (`tsc -b` and `vite build`), and **test** (serve the build and run Playwright). Repos are cloned by the service container itself, not in a sandbox, with git hooks, templates, and submodules disabled. Connections to GitHub from Cloud Run sandboxes can stall, and the sandbox CLI logs its arguments, which would expose the GitHub token.

On Cloud Run, the service container's filesystem looks like this:

```
/                              service container root
├── app/professor              grading server binary
├── usr/local/                 node, pnpm
├── ms-playwright/             headless Chromium
├── opt/build-rootfs/          copy of node:24-slim; the build sandbox's root
│   └── workspace/
│       ├── assessment/        build mounts sandbox-XXXX/assessment here
│       └── home/              build mounts sandbox-XXXX/build-home here
└── tmp/
    └── sandbox-XXXX/          workspace root, one per job
        ├── assessment/        cloned submission
        ├── tests/             cloned test repo
        ├── output/            Playwright results
        ├── home/              HOME for fetch and test
        └── build-home/        HOME for build
```

| Path                          | fetch | build      | test |
| ----------------------------- | ----- | ---------- | ---- |
| `/` (service container root)  | ro    | not visible | ro  |
| `/opt/build-rootfs`           | ro    | ro, as `/` | ro   |
| `sandbox-XXXX/` (and anything not listed below) | rw | not visible | ro |
| `assessment/`                 | rw    | rw, at `/workspace/assessment` | rw |
| `tests/`                      | rw    | not visible | ro  |
| `output/`                     | rw    | not visible | rw  |
| `home/`                       | rw    | not visible | rw  |
| `build-home/`                 | rw    | rw, at `/workspace/home` | ro |
| Network egress                | yes   | no         | no   |


Note that the build and test sandboxes do not allow network egress. This is intentional to prevent untrusted code from accessing external services. When writing tests, you should always intercept and mock network requests instead of relying on real services. Network requests to services running inside the container are fine (like a backend API running inside the container on `localhost`).

Keep in mind that the test step has read access to the cloned test repo. This means untrusted code could potentially attempt to exfiltrate private tests if it can find the appropriate test directory. To prevent this, ensure that stdout/stderr output from untrusted code is not surfaced to applicants. This is mainly a concern if you plan to run Vitest unit tests, not Playwright tests. Silencing logs `vitest.config.ts` should be sufficient.

## CLI Usage

```
professor grade <assessment_repo_path> <test_repo_path>
```
Runs Playwright tests against a submission locally within a docker sandbox and prints results to the terminal.

Before running, ensure you have a professor docker image with the `:latest` tag. Professor will use this image to create sandboxes. `make docker-build` will create this image for you.

```
professor serve [--port|-p <port>]
```
Starts the HTTP grading server. Port defaults to `$PORT` or `8000`. Requires Firebase credentials.

## Architecture

```mermaid
graph TB
    User[Applicant] -->|Submits Assessment| Frontend[App Portal - Frontend]
    Frontend[App Portal - Frontend] -->|Reads Status and Results| User[Applicant]
    Frontend -->|Requests Grading| Backend[App Portal - Backend]

    Backend -->|Creates Documents| Firestore[(Firestore)]
    Backend -->|Enqueues Job| CloudTasks[Queue - Cloud Tasks]

    CloudTasks -->|Delivers Job| Professor[Professor - Cloud Run]

    Professor -->|Updates Documents| Firestore
    Professor -->|Clones Repo| GitHub[GitHub]
    Professor -->|Tests Repo| Playwright[Playwright]

    Firestore -->|Reads Documents| Frontend

    style Frontend fill:#4285f4,color:#fff
    style Backend fill:#4285f4,color:#fff
    style Professor fill:#9334e9,color:#fff
    style Firestore fill:#ffa000,color:#fff
    style CloudTasks fill:#34a853,color:#fff
```

## Tech Stack

- **Language**: Go
- **Runtime**: Node
- **Package Manager**: pnpm
- **Testing**: Playwright
- **Database**: Firestore
- **Deployment**: Docker, Google Cloud, Terraform

## Local Development

Build locally with:

```bash
make build
```

The resulting binary will be `professor`.

With Docker installed and alive, build the image with:

```bash
make docker-build
```

Then run with:

```bash
make docker-run
```

**Make sure you have a .env file in the root directory with `PROJECT_ID` set correctly, and `DEV=true` in order to connect to the firestore emulator**

And now `http://localhost:8000` on your machine should be live!

## Maintenance

Professor requires a **classic** GitHub access token for the [Hack4ImpactUMD](https://github.com/Hack4ImpactUMD) user account to clone private assessment and test repos. The token should have an expiry date to mitigate possible security risks. Before a new application cycle, make sure the token is regenerated ([docs](https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/managing-your-personal-access-tokens#creating-a-personal-access-token-classic)) and set the `PROFESSOR_GITHUB_PAT` secret on GCP.

This token is used both by Professor and the App Portal's scheduled Cloud Function that accepts GitHub invites every minute. A GCP alarm is setup to trigger an incident when the scheduled invite acceptance function receives an error from the GitHub API. This is usually indicative of an expired token.

### Point of Contact

[Ramy Kaddouri](https://github.com/rk234): contact via Slack or the email/phone listed on Slack profile
