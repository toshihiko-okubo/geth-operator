# geth-operator
Kubernetes Operator to run **geth** as a StatefulSet and perform a **two-phase sync**:

1) Bootstrap: `--syncmode=snap --gcmode=full`
2) After sync completion: switch to `--syncmode=full --gcmode=archive`

> ⚠️ Important limitation: switching to `--gcmode=archive` **does not reconstruct historical state** that was already garbage-collected in `gcmode=full`.
> In other words, after switching, the node will keep historical state **from that point forward**, but it will not become a “genesis-to-head full archive node” retroactively.

## Background / Why two phases?

- Snap sync is typically faster to reach the head of the chain.
- Archive mode is expensive, so we only enable it once the node is caught up.

## What this operator does

- Creates a Service for JSON-RPC access.
- Creates a StatefulSet with a PVC for the geth data directory.
- Periodically checks sync state using JSON-RPC:
- `eth_syncing`
- latest block timestamp (`eth_getBlockByNumber("latest")`)
- If completion conditions are met, it updates the StatefulSet pod template args to the “archive phase”.
- Waits for rollout completion.

## API

### `GethNode` (CRD)

Key fields:

- `.spec.syncPolicy.bootstrapArgs`: args during Bootstrapping phase (default `--syncmode=snap --gcmode=full`)
- `.spec.syncPolicy.targetArgs`: args during Archiving phase (default `--syncmode=full --gcmode=archive`)
- `.spec.syncPolicy.finalityCheck`:
- `requireNotSyncing`: require `eth_syncing == false`
- `maxLagBlocks`: require `(highestBlock - currentBlock) <= maxLagBlocks` when syncing object is returned
- `headAgeSeconds`: require `now - latestBlock.timestamp <= headAgeSeconds`

Phases are stored in `.status.phase`:
- `Bootstrapping`
- `Switching`
- `Archiving`
- `Error`

## Getting Started

### Prerequisites
- go version v1.24.6+
- docker version 17.03+.
- kubectl version v1.11.3+.
- Access to a Kubernetes v1.11.3+ cluster.

### To Deploy on the cluster
**Build and push your image to the location specified by `IMG`:**

```sh
make docker-build docker-push IMG=<some-registry>/geth-operator:tag
```

**NOTE:** This image ought to be published in the personal registry you specified.
And it is required to have access to pull the image from the working environment.
Make sure you have the proper permission to the registry if the above commands don’t work.

**Install the CRDs into the cluster:**

```sh
make install
```

**Deploy the Manager to the cluster with the image specified by `IMG`:**

```sh
make deploy IMG=<some-registry>/geth-operator:tag
```

> **NOTE**: If you encounter RBAC errors, you may need to grant yourself cluster-admin
privileges or be logged in as admin.

**Create instances of your solution**
You can apply the samples (examples) from the config/sample:

```sh
kubectl apply -k config/samples/
```

>**NOTE**: Ensure that the samples has default values to test it out.

### To Uninstall
**Delete the instances (CRs) from the cluster:**

```sh
kubectl delete -k config/samples/
```

**Delete the APIs(CRDs) from the cluster:**

```sh
make uninstall
```

**UnDeploy the controller from the cluster:**

```sh
make undeploy
```

## Project Distribution

Following the options to release and provide this solution to the users.

### By providing a bundle with all YAML files

1. Build the installer for the image built and published in the registry:

```sh
make build-installer IMG=<some-registry>/geth-operator:tag
```

**NOTE:** The makefile target mentioned above generates an 'install.yaml'
file in the dist directory. This file contains all the resources built
with Kustomize, which are necessary to install this project without its
dependencies.

2. Using the installer

Users can just run 'kubectl apply -f <URL for YAML BUNDLE>' to install
the project, i.e.:

```sh
kubectl apply -f https://raw.githubusercontent.com/<org>/geth-operator/<tag or branch>/dist/install.yaml
```

### By providing a Helm Chart

1. Build the chart using the optional helm plugin

```sh
kubebuilder edit --plugins=helm/v2-alpha
```

2. See that a chart was generated under 'dist/chart', and users
can obtain this solution from there.

**NOTE:** If you change the project, you need to update the Helm Chart
using the same command above to sync the latest changes. Furthermore,
if you create webhooks, you need to use the above command with
the '--force' flag and manually ensure that any custom configuration
previously added to 'dist/chart/values.yaml' or 'dist/chart/manager/manager.yaml'
is manually re-applied afterwards.

## Contributing
// TODO(user): Add detailed information on how you would like others to contribute to this project

**NOTE:** Run `make help` for more information on all potential `make` targets

More information can be found via the [Kubebuilder Documentation](https://book.kubebuilder.io/introduction.html)

## License

Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
