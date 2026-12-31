/*
 * This file is part of the KubeVirt project
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 *
 */

package services

import (
	networkv1 "github.com/k8snetworkplumbingwg/network-attachment-definition-client/pkg/apis/k8s.cni.cncf.io/v1"

	v1 "kubevirt.io/api/core/v1"
)

// LightWFFCTempPodAnnotation set to "false" on a VMI renders its
// WaitForFirstConsumer temporary pod as a full copy of the launcher pod.
//
// By default the temporary pod only has to bind the VMI's volumes to a node, so
// it leaves out what makes a launcher slow to start and stop: the secondary
// networks (each one a CNI ADD/DEL, and SR-IOV sandboxes that can fail and
// retry), hook sidecars and the guest console log container. Its resource
// requests, node selector, affinity and tolerations are kept, so the scheduler
// places it exactly where the launcher fits, and the volumes bind there.
const LightWFFCTempPodAnnotation = "kubevirt.together.ai/light-wffc-temp-pod"

// LightWFFCTempPod reports whether vmi's temporary pod is rendered lightweight
// and deleted as soon as it is scheduled and its volumes have left
// WaitForFirstConsumer.
func LightWFFCTempPod(vmi *v1.VirtualMachineInstance) bool {
	return vmi.Annotations[LightWFFCTempPodAnnotation] != "false"
}

func dropSecondaryNetworkAnnotations(annotations map[string]string) {
	delete(annotations, networkv1.NetworkAttachmentAnnot)
}
