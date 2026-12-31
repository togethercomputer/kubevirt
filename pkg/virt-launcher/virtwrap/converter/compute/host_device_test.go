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

package compute_test

import (
	"encoding/xml"
	"slices"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	v1 "kubevirt.io/api/core/v1"

	"kubevirt.io/kubevirt/pkg/libvmi"
	"kubevirt.io/kubevirt/pkg/virt-launcher/virtwrap/api"
	"kubevirt.io/kubevirt/pkg/virt-launcher/virtwrap/converter/compute"
)

var _ = Describe("HostDevice Domain Configurator", func() {
	It("Should handle empty variadic arguments", func() {
		vmi := libvmi.New()
		var domain api.Domain

		configurator := compute.NewHostDeviceDomainConfigurator()
		Expect(configurator.Configure(vmi, &domain)).To(Succeed())
		Expect(domain).To(Equal(api.Domain{}))
	})

	DescribeTable("should preserve the order of input devices", func(existing, input []api.HostDevice) {
		vmi := libvmi.New()

		domain := api.Domain{
			Spec: api.DomainSpec{
				Devices: api.Devices{
					HostDevices: existing,
				},
			},
		}

		configurator := compute.NewHostDeviceDomainConfigurator(input)
		Expect(configurator.Configure(vmi, &domain)).To(Succeed())

		expectedDomain := api.Domain{
			Spec: api.DomainSpec{
				Devices: api.Devices{
					HostDevices: slices.Concat(existing, input),
				},
			},
		}
		Expect(domain).To(Equal(expectedDomain))
	},
		Entry("without existing devices",
			nil,
			[]api.HostDevice{
				newHostDevice("hostdevice-generic0", api.HostDevicePCI),
				newHostDevice("gpu-gpu0", api.HostDeviceMDev),
				newHostDevice("sriov-sriov0", api.HostDevicePCI),
			},
		),
		Entry("with existing device",
			[]api.HostDevice{
				newHostDevice("existing-device", api.HostDevicePCI),
			},
			[]api.HostDevice{
				newHostDevice("hostdevice-generic0", api.HostDevicePCI),
				newHostDevice("gpu-gpu0", api.HostDeviceMDev),
				newHostDevice("sriov-sriov0", api.HostDevicePCI),
			},
		),
	)

	Context("option ROM BAR", func() {
		romOff := &api.Rom{Bar: "off"}

		configure := func(vmi *v1.VirtualMachineInstance, devices ...api.HostDevice) []api.HostDevice {
			var domain api.Domain
			Expect(compute.NewHostDeviceDomainConfigurator(devices).Configure(vmi, &domain)).To(Succeed())
			return domain.Spec.Devices.HostDevices
		}

		It("is turned off for every PCI hostdev of an EFI guest that boots from disk", func() {
			devices := configure(libvmi.New(libvmi.WithUefi(false)),
				newHostDevice("gpu-gpu0", api.HostDevicePCI),
				newHostDevice("sriov-ib0", api.HostDevicePCI),
				newHostDevice("hostdevice-nvme0", api.HostDevicePCI),
			)
			for _, d := range devices {
				Expect(d.Rom).To(Equal(romOff), d.Alias.GetName())
			}
		})

		It("leaves mediated devices alone", func() {
			devices := configure(libvmi.New(libvmi.WithUefi(false)), newHostDevice("gpu-vgpu0", api.HostDeviceMDev))
			Expect(devices[0].Rom).To(BeNil())
		})

		It("is left on for BIOS guests", func() {
			devices := configure(libvmi.New(), newHostDevice("gpu-gpu0", api.HostDevicePCI))
			Expect(devices[0].Rom).To(BeNil())
		})

		It("is left on when any hostdev is in the boot order", func() {
			bootable := newHostDevice("sriov-pxe0", api.HostDevicePCI)
			bootable.BootOrder = &api.BootOrder{Order: 1}
			devices := configure(libvmi.New(libvmi.WithUefi(false)), newHostDevice("gpu-gpu0", api.HostDevicePCI), bootable)
			for _, d := range devices {
				Expect(d.Rom).To(BeNil(), d.Alias.GetName())
			}
		})

		It("is left on when the VMI opts out", func() {
			vmi := libvmi.New(libvmi.WithUefi(false), libvmi.WithAnnotation(compute.HostDeviceROMBarAnnotation, "on"))
			devices := configure(vmi, newHostDevice("gpu-gpu0", api.HostDevicePCI))
			Expect(devices[0].Rom).To(BeNil())
		})

		It("renders as <rom bar='off'/> without an enabled attribute", func() {
			out, err := xml.Marshal(api.HostDevice{Type: api.HostDevicePCI, Rom: romOff})
			Expect(err).ToNot(HaveOccurred())
			Expect(string(out)).To(ContainSubstring(`<rom bar="off"></rom>`))
		})
	})
})

func newHostDevice(name, typeString string) api.HostDevice {
	return api.HostDevice{
		Alias: api.NewUserDefinedAlias(name),
		Type:  typeString,
	}
}
