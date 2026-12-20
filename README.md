<picture>
  <source media="(prefers-color-scheme: dark)" srcset="assets/banner-dark.svg">
  <img src="assets/banner-light.svg" alt="Hack4Impact-UMD | Professor" width="450">
</picture>

---

Professor is Hack4Impact-UMD's technical assessment autograder. It runs sandboxed Playwright tests against assessment submissions and reports results to Firestore (when run as a grading worker) or the terminal (when run locally).

Professor is integrated as a grading worker for the [Hack4Impact-UMD Application Portal](apply.umd.hack4impact.org).

## Sandboxing

Professor uses sandboxes to securely execute untrusted assessment code. When run in GCP Cloud Run, professor uses [Cloud Run Sandboxes](https://docs.cloud.google.com/run/docs/configuring/services/sandboxes) for cloning repos, installing dependencies, building assessments, and running playwright tests. When run locally, a docker container is be used. In both cases, the sandboxes limit file system and network access for greater security when executing assessment code. A sandbox can only read and write to in parts of its own working directory depending on the current grading step. For example, build and test steps can't write to the cloned test repo.

Note that the sandbox used for building submissions and running tests does not allow network egress. This is intentional to prevent untrusted code from accessing external services. When writing tests, you should always intercept and mock network requests instead of relying on real services. Network requests to services running inside the container are fine (like a backend API running inside the container on `localhost`).

Keep in mind that the test step has read access to the cloned test repo. This means untrusted code could potentially attempt to exfiltrate private tests if it can find the test appropriate directory. To prevent this, ensure that stdout/stderr output from untrusted code is not surfaced to applicants. This is mainly a concern for vitest unit tests, not playwright tests.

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

