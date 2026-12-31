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
 * Copyright The KubeVirt Authors.
 *
 */

package compute

import (
	"slices"

	v1 "kubevirt.io/api/core/v1"

	"kubevirt.io/kubevirt/pkg/virt-launcher/virtwrap/api"
)

type HostDeviceDomainConfigurator struct {
	hostDevices []api.HostDevice
}

func NewHostDeviceDomainConfigurator(
	devices ...[]api.HostDevice,
) HostDeviceDomainConfigurator {
	return HostDeviceDomainConfigurator{
		hostDevices: slices.Concat(devices...),
	}
}

// HostDeviceROMBarAnnotation set to "on" keeps the PCI option ROM BAR of passthrough devices exposed.
const HostDeviceROMBarAnnotation = "kubevirt.together.ai/hostdev-rom-bar"

func (h HostDeviceDomainConfigurator) Configure(vmi *v1.VirtualMachineInstance, domain *api.Domain) error {
	domain.Spec.Devices.HostDevices = append(domain.Spec.Devices.HostDevices, h.hostDevices...)
	if hideHostDeviceROMBars(vmi, domain.Spec.Devices.HostDevices) {
		for i := range domain.Spec.Devices.HostDevices {
			if domain.Spec.Devices.HostDevices[i].Type == api.HostDevicePCI {
				domain.Spec.Devices.HostDevices[i].Rom = &api.Rom{Bar: "off"}
			}
		}
	}
	return nil
}

// hideHostDeviceROMBars reports whether OVMF can skip the passthrough devices' option ROMs: an EFI guest
// that doesn't boot from any of them. Loading every GPU/NIC/NVMe ROM in BDS costs ~15 s on 8-GPU hosts.
func hideHostDeviceROMBars(vmi *v1.VirtualMachineInstance, hostDevices []api.HostDevice) bool {
	if vmi == nil || !vmi.IsBootloaderEFI() || vmi.Annotations[HostDeviceROMBarAnnotation] == "on" {
		return false
	}
	for i := range hostDevices {
		if hostDevices[i].BootOrder != nil {
			return false
		}
	}
	return true
}
