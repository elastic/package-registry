# Elastic Package Registry (EPR)

## API

Endpoints:

* `/`: Info about the registry
* `/health`: Health of the service. Returns 200 if service is ready.
* `/search`: Search for packages. By default returns all the most recent packages available.
* `/categories`: List of the existing package categories and how many packages are in each category.
* `/package/{name}/{version}`: Info about a package
* `/epr/{name}/{name}-{version}.zip`: Download a package

### /search

The `/search` API endpoint has few additional query parameters. More might be added in the future, but for now these are:

* `kibana.version`: Filters out all the packages which are not compatible with the given Kibana version. If it is set to `7.3.1` and
  a package requires 7.4, the package will not be returned or an older compatible package will be shown.
  By default this endpoint always returns only the newest compatible package.
* `category`: Filters the package by the given category. Available categories can be seen when going to `/categories` endpoint.
* `package`: Filters by a specific package name, for example `mysql`. Returns the most recent version.
* `all`: This can be set to `true` to list all package versions. This is set to `false` by default.
* `type`: Filters by a specific package type, for example `input`.
* `capabilities`: Filters the packages according to the given capabilities. This query parameter accepts a comma-separated list.
* `spec.min` and `spec.max`: Filters the packages by their `format_version` field given the version (major and minor numbers) set in the query parameter. It is not required to set both parameters. Examples:
    - `?spec.min=2.2&spec.max=3.3`
    - `?spec.max=3.3`
    - `?spec.min=3.0`
* `discovery`: Returns the packages that define the `discovery` setting and fulfill the conditions in the query parameter. There are two different options:
    - Based on fields: Packages must include discovery fields in their manifest and all of fields must be included in the list included in the request
        - Example: Packages that contain both `process.pid` and `host.os.name` fields: `?discovery=fields:process.pid,host.os.name`
    - Based on datasets: Packages must include discovery datasets in their manifest and at least one of the datasets must be included in the list included in the request:
        - Example: Packages that contain at least one of `nginx.access` or `nginx.error` datasets: `?discovery=datasets:nginx.access,nginx.error`
* `prerelease`: This can be set to `true` to list prerelease versions of packages. Versions are considered prereleases if they are not stable according to semantic versioning, that is, if they are 0.x versions, or if they contain a prerelease tag. This is set to `false` by default.
* `experimental` (deprecated): This can be set to `true` to list packages considered to be experimental. This is set to `false` by default.

The different query parameters above can be combined, so `?package=mysql&kibana.version=7.3.0` will return all mysql package versions
which are compatible with `7.3.0`.

### /categories

The `/categories` API endpoint has two additional query parameters.

* `prerelease`: This can be set to `true` to list prerelease versions of packages. Versions are considered prereleases if they are not stable according to semantic versioning, that is, if they are 0.x versions, or if they contain a prerelease tag. This is set to `false` by default.
* `experimental` (deprecated): This can be set to `true` to list categories from experimental packages. This is set to `false` by default.
* `include_policy_templates`: This can be set to `true` to include categories from policy templates. This is set to `false` by default.
* `capabilities`: List categories filtering the packages according to the given capabilities. This query parameter accepts a comma-separated list.
* `spec.min` and `spec.max`: List categories filtering the packages by their `format_version` field given the version (major and minor numbers) set in the query parameter. It is not required to set both parameters. Examples:
    - `?spec.min=2.2&spec.max=3.3`
    - `?spec.max=3.3`
    - `?spec.min=3.0`
* `discovery`: List categories filtering the packages that define the `discovery` setting and fulfill the conditions in the query parameter. These query parameter follow the same syntax and behaviour to obtain the corresponding categories as in [`/search` endpoint](#search).

## Package structure

The package structure has been formalized and described using [package specification](https://github.com/elastic/package-spec).
If you need to modify the structure and corresponding implementation of the Package Registry, remember to adjust the spec first.

## Architecture

There are 2 main parts to the package registry:

* Generation of package and content
* Serving content through a simple http endpoint

As much of the endpoints as possible is generated in advance. All package data is pregenerate and is statically served.
The only exceptions here are the `/categories` and `/search` endpoint as they allow query parameters which leads to many
variations and will also get more complex over time.

## Directories

* testdata/package: Contains the packages for testing.

## Running

There are several options to run this for development purposes.

### Go command

We recommend using [GVM](https://github.com/andrewkroh/gvm), same as done in the CI.
This tool allows you to install multiple versions of Go, setting the Go environment in consequence: `eval "$(gvm 1.25.1)"`

To use the correct golang version, run:

```
gvm use $(cat .go-version)
```

Afterwards the service can be started for development with:

```
go run .
```

### Single binary

You can build the `package-registry` binary using [`mage`](https://magefile.org):
```
mage build
```

Once built, the Package Registry can be run as `./package-registry`. Find below
more details about the available configuration options.

### FIPS 140-3

Package Registry can be built against Go's certified FIPS 140-3 crypto module
for deployment in FIPS-regulated environments. See [docs/fips.md](./docs/fips.md)
for build instructions, how to verify a binary, and known limitations.

```bash
mage buildFIPS
```

A `-fips` suffixed Docker image is also published alongside each release
(e.g. `docker.elastic.co/package-registry/package-registry:v1.40.0-fips`).


### Docker

**Deployment**

The following **active** endpoints exist:

* prod, CDN: https://epr.elastic.co

Additionally, the following **frozen** endpoints exist and are **no longer updated**:

* staging, CDN: https://epr-staging.elastic.co
* snapshot, CDN: https://epr-snapshot.elastic.co/
* experimental, CDN: https://epr-experimental.elastic.co
* 7.9, CDN: https://epr-7-9.elastic.co

**General**
```bash
mage dockerBuild main
docker run --rm -it -p 8080:8080 docker.elastic.co/package-registry/package-registry:main
```

**Testing service with local packages**
- Default configuration used in the image: [`config.docker.yml`](./config.docker.yml):

```bash
docker run --rm -it -p 8080:8080 \
  -v /path/to/local/packages:/packages/package-registry \
  docker.elastic.co/package-registry/package-registry:main
```

> [!IMPORTANT]
> When you mount local package directories into the container (e.g., `-v /path/to/packages:/packages/package-registry`), ensure the mounted directory has proper filesystem permissions allowing UID 1000 to read the files. Alternatively, you can run the container as root using `docker run --user 0 ...` if you encounter permission issues.
>
> By default, the registry requires all packages to have a `.sig` signature file. If your local packages are unsigned, disable this check by adding `-e EPR_REQUIRE_PACKAGE_SIGNATURES=false` to the `docker run` command.

**Listening on HTTPS**
```bash
docker run --rm -it -p 8443:8443 \
  -v /etc/ssl/package-registry.key:/etc/ssl/package-registry.key:ro \
  -v /etc/ssl/package-registry.crt:/etc/ssl/package-registry.crt:ro \
  -e EPR_ADDRESS=0.0.0.0:8443
  -e EPR_TLS_KEY=/etc/ssl/package-registry.key \
  -e EPR_TLS_CERT=/etc/ssl/package-registry.crt \
  docker.elastic.co/package-registry/package-registry:main
```

#### Docker images published

We publish Docker images containing only the package registry (they don't
contain any package) for each successful build. Branch and pull request builds
publish two tags, one with the commit SHA and one with the branch name or pull
request number. Release-tag builds publish a single tag, the git tag: the commit
image already exists from the branch build and is not rebuilt.

Branch builds are published to `docker.elastic.co/package-registry/package-registry`
with the commit SHA and the branch name:

* `docker.elastic.co/package-registry/package-registry:f999b7a84d977cd19a379f0cec802aa1ef7ca379` (commit)
* `docker.elastic.co/package-registry/package-registry:main` (branch)

Release-tag builds are published to the same namespace with only the git tag:

* `docker.elastic.co/package-registry/package-registry:v0.2.0` (git tag)

Pull request builds are published to the internal `observability-ci` namespace
instead, with the commit SHA and a `PR-<number>` tag:

* `docker.elastic.co/observability-ci/package-registry:f999b7a84d977cd19a379f0cec802aa1ef7ca379` (commit)
* `docker.elastic.co/observability-ci/package-registry:PR-111`

These images are for Elastic-internal use and are not publicly available.

Each build produces three flavours, distinguished by a tag suffix: the default
image, a UBI-based image (`-ubi`) and a FIPS image (`-fips`), for example
`docker.elastic.co/package-registry/package-registry:main-ubi`.

If you want to run the most recent registry for development, run the `main` tag.

#### Signing published images

The published images are signed with [cosign](https://github.com/sigstore/cosign)
(Sigstore) through the Elastic release team's `unified-release-container-image-signing`
pipeline. All non-pull-request images are signed — branch builds and every tag
build (including prerelease tags such as `v1.2.3-rc1`), in every flavour
(default, `-ubi`, `-fips`). Pull request images (in the `observability-ci`
namespace) are not signed.

How it works:

1. [`publish.sh`](.buildkite/scripts/publish.sh) builds and pushes each image with
   `docker buildx build --metadata-file` and reads the pushed multi-arch manifest
   (OCI image index) digest from that metadata with
   [`jq`](https://jqlang.github.io/jq/), then writes an `<image_ref>@sha256:<digest>`
   line to `package-registry-<flavour>-images-digest.txt`, uploaded as a Buildkite
   artifact. The digest is captured from the build result at push time (no registry
   read-back), so it is this build's exact image. `jq` is installed by the `with_jq`
   helper in [`pre-install-command.sh`](.buildkite/scripts/pre-install-command.sh),
   pinned via the `JQ_VERSION` env variable in [`pipeline.yml`](.buildkite/pipeline.yml).
2. A trigger step in [`pipeline.yml`](.buildkite/pipeline.yml) starts
   `unified-release-container-image-signing`, depending on the `publish` step so
   it runs after the digest artifacts have been uploaded. cosign signs by digest
   with `--recursive` (the index and its child manifests). On branch builds the
   commit tag and the branch tag point to the same index digest, so signing that
   digest covers both; tag builds push and sign only the release-tagged image.
   Either way each flavour is signed once.

The signing pipeline is configured through these environment variables on the
triggered build:

| Variable | Value | Description |
|---|---|---|
| `ARTIFACT_PATTERN` | `package-registry-*-images-digest.txt` | Glob the signing pipeline uses to collect the digest artifacts uploaded by the publish step. |
| `UPLOAD_SIGNATURE` | `true` | Upload the generated cosign signatures. |
| `IMAGES_TAG` | `${BUILDKITE_TAG}` on tag builds, `${BUILDKITE_BRANCH}-${BUILDKITE_COMMIT}` on branch builds | Value used as the cosign `tag=` annotation on the signature. |

##### Distribution images

The [release distribution pipeline](.buildkite/release-package-registry-distribution.yml)
also signs the `docker.elastic.co/package-registry/package-registry-distribution`
images (all flavours: default, `-ubi`, `-fips`). Signatures are stored in the image
repository, so they do not follow a retag to another repository:

| Image | Signed by |
|---|---|
| `package-registry/distribution` | Already signed upstream when it is built (`package-storage-infra`); the release distribution pipeline retags it and, with `SIGN_DISTRIBUTION_IMAGES=true` (the default here, see below), also signs its stack-version tags. |
| `package-registry/package-registry-distribution` | The release distribution pipeline (always). |

[`publish-distribution.sh`](.buildkite/scripts/publish-distribution.sh) uploads
`package-registry-distribution-<distribution>-images-digest.txt` for each
distribution, and the `trigger-sign-release-images` step starts the signing pipeline
with `ARTIFACT_PATTERN=package-registry-distribution-*-images-digest.txt`,
`UPLOAD_SIGNATURE=true` and `IMAGES_TAG` set to the released version. Nothing is
signed on a dry run.

Unlike `publish.sh`, this pipeline *retags* already-built images with
`docker buildx imagetools create` rather than building them, so there is no buildx
build metadata to read the digest from. It instead resolves each pushed tag's digest
with a `crane digest` read-back from the registry (the `with_crane` /
`write_image_digest_file` helpers in
[`publish-distribution.helpers.sh`](.buildkite/scripts/publish-distribution.helpers.sh),
pinned via `CRANE_VERSION`), the same way the other Elastic pipelines feeding
`unified-release-container-image-signing` resolve the signing digest.

Because the digest is resolved from images already in the registry, the signing can
be repeated without retagging: the **Skip retag** input field (`SKIP_RETAG=true`) on a
UI build makes `publish-distribution.sh` skip the `imagetools create` step and only
resolve and upload the digests of the already-pushed tags. Use it to re-run signing for
a previous build (e.g. after a transient signing failure); the images must already
exist in the registry, otherwise the digest resolution fails. It has no effect on a dry
run (nothing is signed then).

The `package-registry-distribution` repository is always signed here. The
`SIGN_DISTRIBUTION_IMAGES` environment variable on the `release-distribution` step
(`true` by default) additionally signs the stack-version tags (e.g. `:<version>`,
`:<version>-ubi`, `:<version>-fips`) pushed to the original
`package-registry/distribution` repository. A cosign signature is stored per
repository and keyed by digest, so even though those images are already signed
upstream by `package-storage-infra`, this adds an explicit signature for the
stack-version tags here rather than relying on the upstream one. Set it to `false`
to sign only the renamed repository.

The images are signed before they are copied to Docker Hub. The signing and copy
triggers are both uploaded dynamically: `trigger-sign-release-images` uploads the
`sign-release-images` trigger, and the copy step
(`trigger-copy-release-images-to-dockerhub`) depends on `trigger-sign-release-images`.
Because [a step that depends on an upload step also depends on everything that step
uploaded](https://buildkite.com/docs/pipelines/configure/depends-on), the copy step
transitively waits for the `async: false` `sign-release-images` build to finish, so
the copy triggers it uploads run after signing — no per-copy `depends_on` is needed.

During the signing rollout, that dependency uses `allow_failure: true`. The copy
still waits for signing, but a signing failure no longer blocks it, keeping the
pre-signing behaviour of publishing to Docker Hub (a failed signing still turns the
build red, which is caught by the failure notification). Flip `allow_failure` back to
`false` once signing has proven stable over a release or two, so that an unsigned
image can no longer reach Docker Hub.

#### Build a Custom Docker Package Registry Image

The official Docker container for the Elastic Package Registry includes all available packages for every Kibana version. For development or specific deployments, you might want to build a custom, smaller container that only includes packages compatible with your target Kibana environment. This results in a much smaller image footprint.

To build your own custom Elastic Package Registry container image, follow these steps:

1.  **Define Your Package Set**: Create or modify the `cmd/distribution/examples/custom-packages.yaml` file to specify the desired package versions. You can filter by `kibana.version`, `spec.max`, and other criteria. All the available settings are documented in the distribution [README](./cmd/distribution/README.md)

2.  **Build the Image**: Run the following command from the root of the repository to build your custom image.

> **Note**: If you use a different configuration file than the default, remember to update the `Dockerfile.custom-registry` accordingly.

```bash
docker build --build-arg GO_VERSION="$(cat .go-version)" -f Dockerfile.custom-registry -t custom-package-registry .
```

**Example: Smaller Image Footprint**

Here is an example of a custom image built with packages compatible with Kibana `>8.18.0` & `>9.0.0`. The resulting image is significantly smaller than the default one.

```bash
 docker images

IMAGE                            ID             DISK USAGE   CONTENT SIZE   EXTRA
custom-package-registry:latest   193b9b282bf2       1.61GB          631MB       
```

You can run your custom registry with the following command:

```bash
docker run --rm -it -p 8080:8080 custom-package-registry
```

### Testing with Kibana

The Docker image of Package Registry is just an empty distribution without any packages.
You can test your own code with Kibana using [elastic-package](https://github.com/elastic/elastic-package).
For that, you need to build a new Package Registry docker image from your required branch:

0. Make sure you've built the Docker image for Package Registry (let's consider in this example `main`):

   ```bash
   mage dockerBuild main
   ```

1. Build `elastic-package` changing the base image used for the Package Registry docker image (use `main` instead of `v1.24.0`):
    - Update the docker image (and docker tag) used for package-registry [here](https://github.com/elastic/elastic-package/blob/db40e519788a4340f21d166e012f7a2298633cc4/internal/stack/versions.go#L9).
        - Dockerfile used in `elastic-package` already [enables the Proxy mode](https://github.com/elastic/elastic-package/blob/db40e519788a4340f21d166e012f7a2298633cc4/internal/stack/_static/Dockerfile.package-registry.tmpl#L9) (more info at [section](#proxy-mode)).

      ```golang
      PackageRegistryBaseImage = "docker.elastic.co/package-registry/package-registry:main"
      ```
    - Build `elastic-package` (follow [elastic-package instructions](https://github.com/elastic/elastic-package/blob/main/README.md#development)).

2. Now you're able to start the stack using Elastic Package (running Elasticsearch, Kibana, Agent and Fleet Server services) with your own Package Registry service:
   ```shell
   elastic-package stack up -v -d
   ```

### Healthcheck

Availability of the service can be queried using the `/health` endpoint. As soon as `/health` returns a 200, the service is ready to handle requests.

## Configuration

Package Registry needs to be configured with the source of packages. This
configuration is loaded by default from the `config.yml` file. An example file
is provided with the distribution.

Cache headers can also be configured in the configuration file. They are used
to inform clients about the amount of time a resource is considered fresh. Check
the reference configuration file for the available settings.

Additional runtime settings can be provided using flags, for more information
about the available flags, use `package-registry -help`. Flags can be provided
also as environment variables, in their uppercased form and prefixed by `EPR_`. For example, the
following commands are equivalent:
```bash
EPR_DRY_RUN=true package-registry
```
```bash
package-registry -dry-run
```

## Troubleshooting

Package Registry can generate debugging logs when started with the `-log-level` flag. For example

```bash
EPR_LOG_LEVEL=debug package-registry
```

```bash
package-registry -log-level debug
```

Or with Docker

```bash
docker run --rm -it -e "EPR_LOG_LEVEL=debug" <docker-image-identifier>
```

## Performance monitoring

Package Registry is instrumented with the [Elastic APM Go Agent](https://www.elastic.co/guide/en/apm/agent/go/2.x/index.html).
This Agent collects some [system and runtime metrics](https://www.elastic.co/guide/en/apm/agent/go/2.x/metrics.html), and detailed information
about every request handled by the service. You can read more about the kind of
information collected for requests in the [APM Guide](https://www.elastic.co/guide/en/apm/guide/8.2/data-model.html).

You can configure the agent to send the data to any APM Server using the following environment variables:

* `ELASTIC_APM_SERVER_URL`: Address of the APM Server. Instrumentation is
  disabled in Package Registry if this variable is not set.
* `ELASTIC_APM_API_KEY`: API key to use to authenticate with the APM Server, if needed.
* `ELASTIC_APM_SECRET_TOKEN`: If configured in the APM Server, this token has to
  be the same in the agents sending data.
* `ELASTIC_APM_TRANSACTION_SAMPLE_RATE`: Sample rate for transaction collection,
  it can be a value from 0.0 to 1.0. 1.0 is the default value, that collects all
  transactions.

You can find a full reference of these and other options in the Elastic APM Go
Agent [configuration guide](https://www.elastic.co/guide/en/apm/agent/go/current/configuration.html).

## Performance profiling

You can enable the HTTP profiler in Package Registry starting it with the `-httpprof <address>` flag.
It will be listening in the given address.

You can read more about this profiler and the available endpoints in the [pprof documentation](https://pkg.go.dev/net/http/pprof).

## Metrics

Package registry can be instrumented to expose Prometheus metrics under `/metrics` endpoint.
By default this endpoint is disabled.

To enable this instrumentation, the required address (host and port) where this endpoint needs
to run must be set using the parameter `metrics-address` (or the `EPR_METRICS_ADDRESS` environment variable).
For example:

```bash
package-registry --metrics-address 0.0.0.0:9000
```

## Proxy Mode

The Docker image of Package Registry is just an empty distribution without any packages.
You can enable in Package Registry the proxy mode. This mode allows to take into account all the packages
from other endpoint as part of the responses.

This mode is enabled with the parameter `-feature-proxy-mode=true` (or `EPR_FEATURE_PROXY_MODE` environment variable).
And it will use by default as proxy endpoint `https://epr.elastic.co`. This endpoint can be customized using the parameter `-proxy-to`
(or `EPR_PROXY_TO`).
For example:

```bash
package-registry --feature-proxy-mode=true -proxy-to=https://epr.elastic.co
```

The `-proxy-to` endpoint must use HTTPS. To allow an HTTP endpoint (e.g. in development or trusted environments), pass `-proxy-allow-insecure` (or `EPR_PROXY_ALLOW_INSECURE`).

### Storage indexers

Elastic Package Registry (EPR) supports multiple ways to retrieve package information. By default, it uses the File system indexer to read packages (folders or zip files) from the paths defined in the `config.yml`.

[Here](./docs/storage_indexers.md#storage-indexers-used-in-elastic-package-registry) you can read more about the different
indexers available in EPR as well as how to test EPR locally using these storage indexers without configuring a remote bucket.


## Release

New versions of the package registry need to be released from time to time. The following steps should be followed to create a new release (the [`release` agent skill](.agents/skills/release/SKILL.md) walks through the same steps):

1. Create a new branch for the release.
2. In `CHANGELOG.md`, rename the Unreleased section to the release version, update its diff link to compare against the new tag and remove the empty subsections.
3. Check the Go runtime is on the latest patch release; if not, bump it in both `.go-version` and `ARG GO_VERSION` in the `Dockerfile`, and add a changelog entry.
4. If `main.go` does not already hold the release version, update it and regenerate the golden files with `mage writeTestGoldenFiles`.
5. Open a pull request and get it merged.
6. Create the release in GitHub with the changelog section as its notes; this creates the tag.
7. Open a post-release pull request that adds a new Unreleased section to the changelog, sets `main.go` to the next patch version and regenerates the golden files.

CI automatically creates a new Docker image which will be available under `docker.elastic.co/package-registry/package-registry:vA.B.C` a few minutes after creating the tag.

After the tag, bots open the downstream pull requests; review and merge them in this order:
1. The staging deployment, then the production deployment. Check the Terraform plan only changes the image tag, and verify each environment once it is online.
2. Once staging is verified, the package storage pull requests that update the registry image and Go dependency.
3. At any point: the elastic-package pull request that updates the registry image in `internal/stack/versions.go`, and the integrations pull request that updates the Go dependency.

If the release adds fields to `/search` or `/package/{name}/{version}` responses, already published packages only expose them after the package storage indexing pipeline recreates the indices.

## Development

See [CONTRIBUTING.md](CONTRIBUTING.md) for setup and the pull request flow, and [AGENTS.md](AGENTS.md) for the contribution rules.

### Running Tests

While developing on a new branch, there are some [Magefile targets](https://github.com/elastic/package-registry/blob/main/magefile.go) available that will help you in this development phase:

- `mage test`: Run all tests.
- `mage check`: Run static checks (format, add license headers, run `go mod tidy`, etc.).
- `mage clean`: Delete generated files (e.g. `package-registry` binary).
- `mage writeTestGoldenFiles`: Re-generate the expected test values of all tests if needed.
    - Examples to use this target:
      - a new package is added under `testdata/package`
      - the `storage/testdata/search-index-all-full.json` file is updated with new packages or new fields.

### Running Benchmarks

There are Go benchmarks for loading and updating the package index with the storage indexers,
and for building the API responses. They can run against a copy of the production index and
report heap metrics. See [docs/benchmarks.md](./docs/benchmarks.md), and
[docs/performance.md](./docs/performance.md) for how production uses memory and CPU.
