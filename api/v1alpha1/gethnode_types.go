/*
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
*/

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// EDIT THIS FILE!  THIS IS SCAFFOLDING FOR YOU TO OWN!

type GethNodePhase string

type SyncPolicy struct {
	// BootstrapMode: geth args for bootstrap phase.
	// Example: ["--syncmode=snap","--gcmode=full"]
	BootstrapArgs []string `json:"bootstrapArgs,omitempty"`

	// TargetMode: geth args for target phase.
	// Example: ["--syncmode=full","--gcmode=archive"]
	TargetArgs []string `json:"targetArgs,omitempty"`

	// When to switch.
	FinalityCheck FinalityCheck `json:"finalityCheck,omitempty"`
}

type FinalityCheck struct {
	// Require eth_syncing == false
	RequireNotSyncing bool `json:"requireNotSyncing,omitempty"`

	// MaxLagBlocks: compare currentBlock to highestBlock (from eth_syncing result)
	// Switch if highest-current <= MaxLagBlocks
	MaxLagBlocks uint64 `json:"maxLagBlocks,omitempty"`

	// HeadAgeSeconds: fetch latest block timestamp and ensure "now - ts <= HeadAgeSeconds"
	HeadAgeSeconds uint64 `json:"headAgeSeconds,omitempty"`
}

type ServiceSpec struct {
	// RPC HTTP endpoint
	HTTP bool `json:"http,omitempty"`
	// WS endpoint
	WS bool `json:"ws,omitempty"`
	// AuthRPC / Engine API (optional)
	AuthRPC bool `json:"authrpc,omitempty"`
}

type VolumeSpec struct {
	Size         string `json:"size,omitempty"`         // e.g. "2Ti"
	StorageClass string `json:"storageClass,omitempty"` // optional
}

type StorageSpec struct {
	Data    VolumeSpec `json:"data,omitempty"`
	Ancient VolumeSpec `json:"ancient,omitempty"`
}

// GethNodeSpec defines the desired state of GethNode
type GethNodeSpec struct {
	Image string `json:"image,omitempty"`

	// Chain/network: used only for labels/args helpers (optional)
	Chain string `json:"chain,omitempty"`

	Replicas *int32 `json:"replicas,omitempty"`

	// ExtraArgs are appended to both phases.
	ExtraArgs []string `json:"extraArgs,omitempty"`

	SyncPolicy SyncPolicy `json:"syncPolicy,omitempty"`

	Service ServiceSpec `json:"service,omitempty"`

	Storage StorageSpec `json:"storage,omitempty"`

	// Resources/NodeSelector/Tolerations etc can be added later.
}

type SyncStatus struct {
	NotSyncing   *bool        `json:"notSyncing,omitempty"`
	CurrentBlock *uint64      `json:"currentBlock,omitempty"`
	HighestBlock *uint64      `json:"highestBlock,omitempty"`
	HeadTime     *int64       `json:"headTime,omitempty"` // unix seconds
	LastChecked  *metav1.Time `json:"lastChecked,omitempty"`
}

const (
	PhaseBootstrapping GethNodePhase = "Bootstrapping" // snap/full
	PhaseSwitching     GethNodePhase = "Switching"     // rolling update中
	PhaseArchiving     GethNodePhase = "Archiving"     // full/archive (切替後)
	PhaseError         GethNodePhase = "Error"
)

// GethNodeStatus defines the observed state of GethNode.
type GethNodeStatus struct {
	Phase GethNodePhase `json:"phase,omitempty"`

	ObservedStatefulSetRevision string `json:"observedStatefulSetRevision,omitempty"`

	Sync SyncStatus `json:"sync,omitempty"`

	LastTransitionTime *metav1.Time `json:"lastTransitionTime,omitempty"`

	Message string `json:"message,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status

// GethNode is the Schema for the gethnodes API
type GethNode struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec defines the desired state of GethNode
	// +required
	Spec GethNodeSpec `json:"spec"`

	// status defines the observed state of GethNode
	// +optional
	Status GethNodeStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// GethNodeList contains a list of GethNode
type GethNodeList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []GethNode `json:"items"`
}

func init() {
	SchemeBuilder.Register(&GethNode{}, &GethNodeList{})
}
