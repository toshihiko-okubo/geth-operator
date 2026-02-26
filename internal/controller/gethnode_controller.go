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

package controller

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	gethv1alpha1 "github.com/toshihiko-okubo/geth-operator/api/v1alpha1"
)

// GethNodeReconciler reconciles a GethNode object
type GethNodeReconciler struct {
	client.Client
	HTTPClient *http.Client
	Scheme     *runtime.Scheme
}

// +kubebuilder:rbac:groups=geth.example.com,resources=gethnodes,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=geth.example.com,resources=gethnodes/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=geth.example.com,resources=gethnodes/finalizers,verbs=update

// Reconcile is part of the main kubernetes reconciliation loop which aims to
// move the current state of the cluster closer to the desired state.
// TODO(user): Modify the Reconcile function to compare the state specified by
// the GethNode object against the actual cluster state, and then
// perform operations to make the cluster state reflect the state specified by
// the user.
//
// For more details, check Reconcile and its Result here:
// - https://pkg.go.dev/sigs.k8s.io/controller-runtime@v0.23.1/pkg/reconcile
func (r *GethNodeReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	_ = logf.FromContext(ctx)

	var node gethv1alpha1.GethNode
	if err := r.Get(ctx, req.NamespacedName, &node); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	// default phase
	if node.Status.Phase == "" {
		if err := r.setPhase(ctx, &node, gethv1alpha1.PhaseBootstrapping, "init"); err != nil {
			return ctrl.Result{}, err
		}
	}

	// ensure Service + StatefulSet exist
	svc := desiredService(&node)
	if err := controllerutil.SetControllerReference(&node, svc, r.Scheme); err != nil {
		return ctrl.Result{}, err
	}
	if err := r.applyService(ctx, svc); err != nil {
		return ctrl.Result{}, err
	}

	sts := desiredStatefulSet(&node)
	if err := controllerutil.SetControllerReference(&node, sts, r.Scheme); err != nil {
		return ctrl.Result{}, err
	}
	if err := r.applyStatefulSet(ctx, sts); err != nil {
		return ctrl.Result{}, err
	}

	// Read current sts to observe revision/status
	var current appsv1.StatefulSet
	if err := r.Get(ctx, types.NamespacedName{Name: sts.Name, Namespace: sts.Namespace}, &current); err != nil {
		return ctrl.Result{}, err
	}

	// Phase logic
	switch node.Status.Phase {
	case gethv1alpha1.PhaseBootstrapping:
		// check sync completion
		ok, syncStat, msg, err := r.checkSyncCompletion(ctx, &node)
		if err != nil {
			_ = r.setMessage(ctx, &node, fmt.Sprintf("sync check error: %v", err))
			return ctrl.Result{RequeueAfter: 20 * time.Second}, nil
		}
		_ = r.updateSyncStatus(ctx, &node, syncStat)

		if ok {
			// switch
			if err := r.setPhase(ctx, &node, gethv1alpha1.PhaseSwitching, msg); err != nil {
				return ctrl.Result{}, err
			}
			return ctrl.Result{RequeueAfter: 2 * time.Second}, nil
		}
		return ctrl.Result{RequeueAfter: 30 * time.Second}, nil

	case gethv1alpha1.PhaseSwitching:
		// wait rollout: ensure sts updateRevision == currentRevision, ready replicas == replicas
		desiredReplicas := int32(1)
		if node.Spec.Replicas != nil {
			desiredReplicas = *node.Spec.Replicas
		}
		if current.Status.UpdatedReplicas == desiredReplicas && current.Status.ReadyReplicas == desiredReplicas {
			if err := r.setPhase(ctx, &node, gethv1alpha1.PhaseArchiving, "rollout complete"); err != nil {
				return ctrl.Result{}, err
			}
			return ctrl.Result{RequeueAfter: 5 * time.Second}, nil
		}
		return ctrl.Result{RequeueAfter: 10 * time.Second}, nil

	case gethv1alpha1.PhaseArchiving:
		// optional: keep updating sync status for visibility
		_, syncStat, _, _ := r.checkSyncCompletion(ctx, &node)
		_ = r.updateSyncStatus(ctx, &node, syncStat)
		return ctrl.Result{RequeueAfter: 60 * time.Second}, nil

	default:
		return ctrl.Result{RequeueAfter: 60 * time.Second}, nil
	}
}

// SetupWithManager sets up the controller with the Manager.
func (r *GethNodeReconciler) SetupWithManager(mgr ctrl.Manager) error {
	if r.HTTPClient == nil {
		r.HTTPClient = &http.Client{Timeout: 5 * time.Second}
	}
	return ctrl.NewControllerManagedBy(mgr).
		For(&gethv1alpha1.GethNode{}).
		Owns(&appsv1.StatefulSet{}).
		Owns(&corev1.Service{}).
		Complete(r)
}

func desiredService(n *gethv1alpha1.GethNode) *corev1.Service {
	name := n.Name + "-rpc"
	ports := []corev1.ServicePort{}
	if n.Spec.Service.HTTP {
		ports = append(ports, corev1.ServicePort{Name: "http", Port: 8545, TargetPort: intstr.FromInt32(8545)})
	}
	if n.Spec.Service.WS {
		ports = append(ports, corev1.ServicePort{Name: "ws", Port: 8546, TargetPort: intstr.FromInt32(8546)})
	}
	if n.Spec.Service.AuthRPC {
		ports = append(ports, corev1.ServicePort{Name: "authrpc", Port: 8551, TargetPort: intstr.FromInt32(8551)})
	}
	// ensure at least http for operator checks
	if len(ports) == 0 {
		ports = append(ports, corev1.ServicePort{Name: "http", Port: 8545, TargetPort: intstr.FromInt32(8545)})
	}

	return &corev1.Service{
		ObjectMeta: ctrl.ObjectMeta{
			Name:      name,
			Namespace: n.Namespace,
			Labels: map[string]string{
				"app.kubernetes.io/name": "geth",
				"gethnode":               n.Name,
			},
		},
		Spec: corev1.ServiceSpec{
			Selector: map[string]string{
				"app.kubernetes.io/name": "geth",
				"gethnode":               n.Name,
			},
			Ports: ports,
		},
	}
}

func desiredStatefulSet(n *gethv1alpha1.GethNode) *appsv1.StatefulSet {
	replicas := int32(1)
	if n.Spec.Replicas != nil {
		replicas = *n.Spec.Replicas
	}

	image := n.Spec.Image
	if image == "" {
		image = "ethereum/client-go:v1.14.11" // example default; pin in your env
	}

	// Phase decides args
	args := []string{
		"--datadir=/data",
		"--datadir.ancient=/ancient",
		"--http", "--http.addr=0.0.0.0", "--http.port=8545",
		"--http.api=eth,net,web3",
	}
	// minimal: add ws/authrpc only if enabled
	if n.Spec.Service.WS {
		args = append(args, "--ws", "--ws.addr=0.0.0.0", "--ws.port=8546")
	}
	if n.Spec.Service.AuthRPC {
		// In real setup, mount jwt secret.
		args = append(args, "--authrpc.addr=0.0.0.0", "--authrpc.port=8551")
	}

	switch n.Status.Phase {
	case gethv1alpha1.PhaseArchiving, gethv1alpha1.PhaseSwitching:
		args = append(args, n.Spec.SyncPolicy.TargetArgs...)
	default:
		args = append(args, n.Spec.SyncPolicy.BootstrapArgs...)
	}
	args = append(args, n.Spec.ExtraArgs...)

	// defaults if not provided
	if len(n.Spec.SyncPolicy.BootstrapArgs) == 0 {
		args = append(args, "--syncmode=snap", "--gcmode=full")
	}
	if len(n.Spec.SyncPolicy.TargetArgs) == 0 && (n.Status.Phase == gethv1alpha1.PhaseSwitching || n.Status.Phase == gethv1alpha1.PhaseArchiving) {
		args = append(args, "--syncmode=full", "--gcmode=archive")
	}

	stsName := n.Name
	labels := map[string]string{
		"app.kubernetes.io/name": "geth",
		"gethnode":               n.Name,
	}

	// storage
	dataSize := n.Spec.Storage.Data.Size
	if dataSize == "" {
		dataSize = "1Ti"
	}
	ancientSize := n.Spec.Storage.Ancient.Size
	if ancientSize == "" {
		ancientSize = "1Ti"
	}

	dataPVC := corev1.PersistentVolumeClaim{
		ObjectMeta: ctrl.ObjectMeta{Name: "data"},
		Spec: corev1.PersistentVolumeClaimSpec{
			AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
			Resources: corev1.VolumeResourceRequirements{
				Requests: corev1.ResourceList{
					corev1.ResourceStorage: resourceMustParse(dataSize),
				},
			},
		},
	}
	if sc := n.Spec.Storage.Data.StorageClass; sc != "" {
		dataPVC.Spec.StorageClassName = &sc
	}

	ancientPVC := corev1.PersistentVolumeClaim{
		ObjectMeta: ctrl.ObjectMeta{Name: "ancient"},
		Spec: corev1.PersistentVolumeClaimSpec{
			AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
			Resources: corev1.VolumeResourceRequirements{
				Requests: corev1.ResourceList{
					corev1.ResourceStorage: resourceMustParse(ancientSize),
				},
			},
		},
	}
	if sc := n.Spec.Storage.Ancient.StorageClass; sc != "" {
		ancientPVC.Spec.StorageClassName = &sc
	}

	return &appsv1.StatefulSet{
		ObjectMeta: ctrl.ObjectMeta{
			Name:      stsName,
			Namespace: n.Namespace,
			Labels:    labels,
		},
		Spec: appsv1.StatefulSetSpec{
			Replicas:    &replicas,
			ServiceName: stsName + "-headless",
			Selector: &metav1.LabelSelector{
				MatchLabels: labels,
			},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: ctrl.ObjectMeta{
					Labels: labels,
					Annotations: map[string]string{
						// ensure rollout when phase changes; simplest: embed phase
						"geth-operator/phase": string(n.Status.Phase),
					},
				},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{
						{
							Name:  "geth",
							Image: image,
							Args:  args,
							Ports: []corev1.ContainerPort{
								{Name: "http", ContainerPort: 8545},
							},
							VolumeMounts: []corev1.VolumeMount{
								{Name: "data", MountPath: "/data"},
								{Name: "ancient", MountPath: "/ancient"},
							},
							ReadinessProbe: &corev1.Probe{
								PeriodSeconds:    10,
								FailureThreshold: 6,
								ProbeHandler: corev1.ProbeHandler{
									Exec: &corev1.ExecAction{
										Command: []string{"/bin/sh", "-c", "wget -qO- --post-data '{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"web3_clientVersion\",\"params\":[]}' http://127.0.0.1:8545 >/dev/null"},
									},
								},
							},
						},
					},
				},
			},
			VolumeClaimTemplates: []corev1.PersistentVolumeClaim{dataPVC, ancientPVC},
		},
	}
}

func (r *GethNodeReconciler) applyService(ctx context.Context, desired *corev1.Service) error {
	var existing corev1.Service
	err := r.Get(ctx, types.NamespacedName{Name: desired.Name, Namespace: desired.Namespace}, &existing)
	if apierrors.IsNotFound(err) {
		return r.Create(ctx, desired)
	}
	if err != nil {
		return err
	}
	// Patch minimal fields (keep ClusterIP)
	desired.Spec.ClusterIP = existing.Spec.ClusterIP
	existing.Labels = desired.Labels
	existing.Spec.Ports = desired.Spec.Ports
	existing.Spec.Selector = desired.Spec.Selector
	return r.Update(ctx, &existing)
}

func (r *GethNodeReconciler) applyStatefulSet(ctx context.Context, desired *appsv1.StatefulSet) error {
	var existing appsv1.StatefulSet
	err := r.Get(ctx, types.NamespacedName{Name: desired.Name, Namespace: desired.Namespace}, &existing)
	if apierrors.IsNotFound(err) {
		return r.Create(ctx, desired)
	}
	if err != nil {
		return err
	}
	existing.Labels = desired.Labels
	existing.Spec.Replicas = desired.Spec.Replicas
	existing.Spec.Template = desired.Spec.Template
	existing.Spec.Selector = desired.Spec.Selector
	existing.Spec.VolumeClaimTemplates = desired.Spec.VolumeClaimTemplates
	return r.Update(ctx, &existing)
}

// ---------- phase/status helpers ----------

func (r *GethNodeReconciler) setPhase(ctx context.Context, n *gethv1alpha1.GethNode, phase gethv1alpha1.GethNodePhase, msg string) error {
	now := metav1.Now()
	n.Status.Phase = phase
	n.Status.LastTransitionTime = &now
	n.Status.Message = msg
	return r.Status().Update(ctx, n)
}

func (r *GethNodeReconciler) setMessage(ctx context.Context, n *gethv1alpha1.GethNode, msg string) error {
	n.Status.Message = msg
	return r.Status().Update(ctx, n)
}

func (r *GethNodeReconciler) updateSyncStatus(ctx context.Context, n *gethv1alpha1.GethNode, s gethv1alpha1.SyncStatus) error {
	n.Status.Sync = s
	return r.Status().Update(ctx, n)
}

// ---------- sync check via JSON-RPC ----------

type rpcReq struct {
	JSONRPC string      `json:"jsonrpc"`
	ID      int         `json:"id"`
	Method  string      `json:"method"`
	Params  interface{} `json:"params"`
}

type rpcResp struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      int             `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

func (r *GethNodeReconciler) checkSyncCompletion(ctx context.Context, n *gethv1alpha1.GethNode) (bool, gethv1alpha1.SyncStatus, string, error) {
	policy := n.Spec.SyncPolicy.FinalityCheck
	// defaults
	if policy.RequireNotSyncing == false && policy.MaxLagBlocks == 0 && policy.HeadAgeSeconds == 0 {
		policy.RequireNotSyncing = true
		policy.MaxLagBlocks = 3
		policy.HeadAgeSeconds = 120
	}

	status := gethv1alpha1.SyncStatus{}
	now := metav1.Now()
	status.LastChecked = &now

	baseURL := fmt.Sprintf("http://%s.%s.svc:8545", n.Name+"-rpc", n.Namespace)

	// 1) eth_syncing
	notSyncing := false
	var current, highest uint64
	syncingRes, err := r.rpcCall(ctx, baseURL, "eth_syncing", []interface{}{})
	if err != nil {
		return false, status, "", err
	}
	if string(syncingRes) == "false" {
		notSyncing = true
	} else {
		// object: {startingBlock, currentBlock, highestBlock, ...} as hex strings
		var obj map[string]string
		if err := json.Unmarshal(syncingRes, &obj); err == nil {
			current = mustHexToU64(obj["currentBlock"])
			highest = mustHexToU64(obj["highestBlock"])
		}
	}

	status.NotSyncing = &notSyncing
	if current != 0 {
		status.CurrentBlock = &current
	}
	if highest != 0 {
		status.HighestBlock = &highest
	}

	// 2) latest block time
	blkRes, err := r.rpcCall(ctx, baseURL, "eth_getBlockByNumber", []interface{}{"latest", false})
	if err != nil {
		return false, status, "", err
	}
	var blk struct {
		Timestamp string `json:"timestamp"`
		Number    string `json:"number"`
	}
	if err := json.Unmarshal(blkRes, &blk); err == nil {
		ts := int64(mustHexToU64(blk.Timestamp))
		status.HeadTime = &ts
	}

	// decide
	if policy.RequireNotSyncing && !notSyncing {
		return false, status, "still syncing", nil
	}
	if policy.MaxLagBlocks > 0 && highest > 0 && current > 0 {
		lag := highest - current
		if lag > policy.MaxLagBlocks {
			return false, status, fmt.Sprintf("lag too high: %d", lag), nil
		}
	}
	if policy.HeadAgeSeconds > 0 && status.HeadTime != nil {
		age := time.Now().Unix() - *status.HeadTime
		if age > int64(policy.HeadAgeSeconds) {
			return false, status, fmt.Sprintf("head too old: %ds", age), nil
		}
	}

	return true, status, "sync complete; switching to archive phase", nil
}

func (r *GethNodeReconciler) rpcCall(ctx context.Context, url, method string, params interface{}) (json.RawMessage, error) {
	body, _ := json.Marshal(rpcReq{
		JSONRPC: "2.0",
		ID:      1,
		Method:  method,
		Params:  params,
	})
	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("content-type", "application/json")
	resp, err := r.HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var out rpcResp
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	if out.Error != nil {
		return nil, fmt.Errorf("rpc error %d: %s", out.Error.Code, out.Error.Message)
	}
	return out.Result, nil
}

func mustHexToU64(s string) uint64 {
	// expects 0x...
	if len(s) >= 2 && s[0:2] == "0x" {
		s = s[2:]
	}
	if s == "" {
		return 0
	}
	v, _ := strconv.ParseUint(s, 16, 64)
	return v
}

func resourceMustParse(s string) resource.Quantity {
	q, err := resource.ParseQuantity(s)
	if err != nil {
		panic(err)
	}
	return q
}
