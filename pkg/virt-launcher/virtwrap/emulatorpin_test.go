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

package virtwrap

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"go.uber.org/mock/gomock"
	"golang.org/x/sys/unix"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	v1 "kubevirt.io/api/core/v1"

	"kubevirt.io/kubevirt/pkg/virt-launcher/virtwrap/api"
	"kubevirt.io/kubevirt/pkg/virt-launcher/virtwrap/cli"
)

func numaPassthroughSpec() *api.DomainSpec {
	return &api.DomainSpec{
		CPU: api.CPU{NUMA: &api.NUMA{Cells: []api.NUMACell{{ID: "0", CPUs: "0-1"}, {ID: "1", CPUs: "2-3"}}}},
		CPUTune: &api.CPUTune{
			VCPUPin:     []api.CPUTuneVCPUPin{{VCPU: 0, CPUSet: "10"}, {VCPU: 1, CPUSet: "11"}, {VCPU: 2, CPUSet: "60"}, {VCPU: 3, CPUSet: "61"}},
			EmulatorPin: &api.CPUEmulatorPin{CPUSet: "88"},
		},
		MemoryBacking: &api.MemoryBacking{Allocation: &api.MemoryAllocation{Mode: api.MemoryAllocationModeImmediate}},
	}
}

var _ = Describe("late emulator pin", func() {
	var vmi *v1.VirtualMachineInstance

	BeforeEach(func() {
		vmi = &v1.VirtualMachineInstance{ObjectMeta: metav1.ObjectMeta{Name: "vm", Namespace: "ns"}}
	})

	Context("widenEmulatorPinForPrealloc", func() {
		It("widens emulatorpin to the emulator and every vCPU CPU for multi-node immediate allocation", func() {
			spec := numaPassthroughSpec()
			isolated, err := widenEmulatorPinForPrealloc(vmi, spec)
			Expect(err).ToNot(HaveOccurred())
			Expect(isolated).To(Equal("88"))
			Expect(spec.CPUTune.EmulatorPin.CPUSet).To(Equal("10,11,60,61,88"))
		})

		DescribeTable("leaves the domain alone", func(mutate func(*api.DomainSpec, *v1.VirtualMachineInstance)) {
			spec := numaPassthroughSpec()
			mutate(spec, vmi)
			isolated, err := widenEmulatorPinForPrealloc(vmi, spec)
			Expect(err).ToNot(HaveOccurred())
			Expect(isolated).To(BeEmpty())
			if spec.CPUTune != nil && spec.CPUTune.EmulatorPin != nil {
				Expect(spec.CPUTune.EmulatorPin.CPUSet).To(Equal("88"))
			}
		},
			Entry("when the VMI opts out", func(_ *api.DomainSpec, v *v1.VirtualMachineInstance) {
				v.Annotations = map[string]string{LateEmulatorPinAnnotation: "false"}
			}),
			Entry("with a single guest NUMA cell", func(s *api.DomainSpec, _ *v1.VirtualMachineInstance) {
				s.CPU.NUMA.Cells = s.CPU.NUMA.Cells[:1]
			}),
			Entry("without immediate allocation", func(s *api.DomainSpec, _ *v1.VirtualMachineInstance) {
				s.MemoryBacking.Allocation = nil
			}),
			Entry("without an isolated emulator thread", func(s *api.DomainSpec, _ *v1.VirtualMachineInstance) {
				s.CPUTune.EmulatorPin = nil
			}),
			Entry("without cputune", func(s *api.DomainSpec, _ *v1.VirtualMachineInstance) {
				s.CPUTune = nil
			}),
		)
	})

	Context("restoring", func() {
		var (
			ctrl     *gomock.Controller
			dom      *cli.MockVirDomain
			tmp      string
			pinned   map[int][]int
			origDirs []string
			origProc string
			origSet  func(int, []int) error
		)

		writeThread := func(pid, tid int, comm string) {
			dir := filepath.Join(tmp, "proc", strconv.Itoa(pid), "task", strconv.Itoa(tid))
			Expect(os.MkdirAll(dir, 0o755)).To(Succeed())
			Expect(os.WriteFile(filepath.Join(dir, "comm"), []byte(comm+"\n"), 0o644)).To(Succeed())
		}

		BeforeEach(func() {
			ctrl = gomock.NewController(GinkgoT())
			dom = cli.NewMockVirDomain(ctrl)
			tmp = GinkgoT().TempDir()
			pinned = map[int][]int{}
			origDirs, origProc, origSet = qemuPidDirs, procRoot, setThreadAffine
			qemuPidDirs = []string{filepath.Join(tmp, "run")}
			procRoot = filepath.Join(tmp, "proc")
			setThreadAffine = func(tid int, cpus []int) error {
				pinned[tid] = cpus
				return nil
			}
			Expect(os.MkdirAll(qemuPidDirs[0], 0o755)).To(Succeed())
			Expect(os.WriteFile(filepath.Join(qemuPidDirs[0], "ns_vm.pid"), []byte("98\n"), 0o644)).To(Succeed())
			writeThread(98, 98, "qemu-kvm")
			writeThread(98, 100, "CPU 0/KVM")
			writeThread(98, 101, "IO iothread1")
			writeThread(98, 102, "IO mon_iothread")
			writeThread(98, 103, "TC tc-ram-node1")
			writeThread(98, 104, "vhost-98")
		})

		AfterEach(func() {
			qemuPidDirs, procRoot, setThreadAffine = origDirs, origProc, origSet
		})

		It("re-pins the emulator and every non-vCPU, non-iothread QEMU thread and clears the pending pin", func() {
			dom.EXPECT().PinEmulator(gomock.Any(), affectDomainLiveAndConfigLibvirtFlags).DoAndReturn(
				func(cpuMap []bool, _ interface{}) error {
					Expect(cpuMap).To(HaveLen(89))
					Expect(cpuMap[88]).To(BeTrue())
					return nil
				})
			dom.EXPECT().GetXMLDesc(gomock.Any()).Return(`<domain><cputune><iothreadpin iothread="1" cpuset="88"/></cputune></domain>`, nil)

			l := &LibvirtDomainManager{pendingIsolatedEmulatorCPUs: "88"}
			l.restoreLateEmulatorPin(vmi, dom)

			Expect(l.pendingIsolatedEmulatorCPUs).To(BeEmpty())
			Expect(pinned).To(HaveKeyWithValue(98, []int{88}))
			Expect(pinned).To(HaveKeyWithValue(102, []int{88}))
			Expect(pinned).To(HaveKeyWithValue(103, []int{88}))
			Expect(pinned).To(HaveKeyWithValue(104, []int{88}))
			Expect(pinned).ToNot(HaveKey(100))
			Expect(pinned).ToNot(HaveKey(101))
		})

		It("re-pins iothreads too when none are explicitly pinned", func() {
			dom.EXPECT().PinEmulator(gomock.Any(), gomock.Any()).Return(nil)
			dom.EXPECT().GetXMLDesc(gomock.Any()).Return(`<domain></domain>`, nil)

			l := &LibvirtDomainManager{pendingIsolatedEmulatorCPUs: "88"}
			l.restoreLateEmulatorPin(vmi, dom)

			Expect(pinned).To(HaveKey(101))
		})

		It("ignores threads that exit during the sweep", func() {
			setThreadAffine = func(tid int, cpus []int) error {
				if tid == 103 {
					return unix.ESRCH
				}
				pinned[tid] = cpus
				return nil
			}
			dom.EXPECT().PinEmulator(gomock.Any(), gomock.Any()).Return(nil)
			dom.EXPECT().GetXMLDesc(gomock.Any()).Return(`<domain></domain>`, nil)

			l := &LibvirtDomainManager{pendingIsolatedEmulatorCPUs: "88"}
			l.restoreLateEmulatorPin(vmi, dom)

			Expect(l.pendingIsolatedEmulatorCPUs).To(BeEmpty())
		})

		It("keeps the pin pending for the next sync when libvirt refuses", func() {
			dom.EXPECT().PinEmulator(gomock.Any(), gomock.Any()).Return(errors.New("boom"))

			l := &LibvirtDomainManager{pendingIsolatedEmulatorCPUs: "88"}
			l.restoreLateEmulatorPin(vmi, dom)

			Expect(l.pendingIsolatedEmulatorCPUs).To(Equal("88"))
			Expect(pinned).To(BeEmpty())
		})

		It("keeps the pin pending when a thread can't be re-pinned", func() {
			setThreadAffine = func(tid int, _ []int) error { return unix.EPERM }
			dom.EXPECT().PinEmulator(gomock.Any(), gomock.Any()).Return(nil)
			dom.EXPECT().GetXMLDesc(gomock.Any()).Return(`<domain></domain>`, nil)

			l := &LibvirtDomainManager{pendingIsolatedEmulatorCPUs: "88"}
			l.restoreLateEmulatorPin(vmi, dom)

			Expect(l.pendingIsolatedEmulatorCPUs).To(Equal("88"))
		})

		It("does nothing without a pending pin", func() {
			l := &LibvirtDomainManager{}
			l.restoreLateEmulatorPin(vmi, dom)
			Expect(pinned).To(BeEmpty())
		})
	})
})
