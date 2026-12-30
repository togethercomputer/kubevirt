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
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"

	v1 "kubevirt.io/api/core/v1"
	"kubevirt.io/client-go/log"

	hw_utils "kubevirt.io/kubevirt/pkg/util/hardware"
	"kubevirt.io/kubevirt/pkg/virt-launcher/virtwrap/api"
	"kubevirt.io/kubevirt/pkg/virt-launcher/virtwrap/cli"
)

// LateEmulatorPinAnnotation set to "false" on a VMI disables the late emulator pin.
const LateEmulatorPinAnnotation = "kubevirt.together.ai/late-emulator-pin"

const maxCPUSetSize = 4096

var (
	qemuPidDirs     = []string{"/run/libvirt/qemu/run", "/run/libvirt/qemu"}
	procRoot        = "/proc"
	vcpuThreadComm  = regexp.MustCompile(`^CPU \d+/KVM$`)
	ioThreadComm    = regexp.MustCompile(`^IO iothread\d+$`)
	setThreadAffine = func(tid int, cpus []int) error {
		var set unix.CPUSet
		for _, c := range cpus {
			set.Set(c)
		}
		return unix.SchedSetaffinity(tid, &set)
	}
)

// widenEmulatorPinForPrealloc widens <emulatorpin> to every vCPU CPU as well, so libvirt
// builds a NUMA-local thread-context for each guest memory backend and QEMU preallocates
// hugepages on CPUs of the backend's own host node instead of on the single isolated
// emulator CPU. It returns the original (isolated) cpuset, or "" when it did nothing.
func widenEmulatorPinForPrealloc(vmi *v1.VirtualMachineInstance, spec *api.DomainSpec) (string, error) {
	if vmi.Annotations[LateEmulatorPinAnnotation] == "false" {
		return "", nil
	}
	if spec.CPUTune == nil || spec.CPUTune.EmulatorPin == nil || len(spec.CPUTune.VCPUPin) == 0 {
		return "", nil
	}
	if spec.MemoryBacking == nil || spec.MemoryBacking.Allocation == nil ||
		spec.MemoryBacking.Allocation.Mode != api.MemoryAllocationModeImmediate {
		return "", nil
	}
	if spec.CPU.NUMA == nil || len(spec.CPU.NUMA.Cells) < 2 {
		return "", nil
	}

	isolated := spec.CPUTune.EmulatorPin.CPUSet
	cpus, err := hw_utils.ParseCPUSetLine(isolated, maxCPUSetSize)
	if err != nil {
		return "", fmt.Errorf("parsing emulatorpin cpuset %q: %v", isolated, err)
	}
	union := map[int]struct{}{}
	for _, c := range cpus {
		union[c] = struct{}{}
	}
	for _, pin := range spec.CPUTune.VCPUPin {
		pinned, err := hw_utils.ParseCPUSetLine(pin.CPUSet, maxCPUSetSize)
		if err != nil {
			return "", fmt.Errorf("parsing vcpupin cpuset %q: %v", pin.CPUSet, err)
		}
		for _, c := range pinned {
			union[c] = struct{}{}
		}
	}
	spec.CPUTune.EmulatorPin.CPUSet = formatCPUSet(union)
	return isolated, nil
}

func formatCPUSet(set map[int]struct{}) string {
	cpus := make([]int, 0, len(set))
	for c := range set {
		cpus = append(cpus, c)
	}
	sort.Ints(cpus)
	parts := make([]string, len(cpus))
	for i, c := range cpus {
		parts[i] = strconv.Itoa(c)
	}
	return strings.Join(parts, ",")
}

// restoreLateEmulatorPin moves the emulator and every QEMU thread that is neither a vCPU
// nor an explicitly pinned iothread back onto the isolated emulator CPUs.
func (l *LibvirtDomainManager) restoreLateEmulatorPin(vmi *v1.VirtualMachineInstance, dom cli.VirDomain) {
	isolated := l.pendingIsolatedEmulatorCPUs
	if isolated == "" {
		return
	}
	logger := log.Log.Object(vmi)
	if err := restoreEmulatorPin(dom, api.VMINamespaceKeyFunc(vmi), isolated); err != nil {
		// Fail open: the guest runs correctly; only the emulator shares the vCPU CPUs until
		// the next SyncVMI retries this.
		logger.Reason(err).Errorf("late emulator pin: failed to restore emulator threads to %s, will retry", isolated)
		return
	}
	l.pendingIsolatedEmulatorCPUs = ""
	logger.Infof("late emulator pin: emulator threads restored to %s", isolated)
}

func restoreEmulatorPin(dom cli.VirDomain, domainName, isolated string) error {
	cpus, err := hw_utils.ParseCPUSetLine(isolated, maxCPUSetSize)
	if err != nil {
		return err
	}
	cpuMap := make([]bool, maxSlice(cpus)+1)
	for _, c := range cpus {
		cpuMap[c] = true
	}
	if err := dom.PinEmulator(cpuMap, affectDomainLiveAndConfigLibvirtFlags); err != nil {
		return fmt.Errorf("PinEmulator: %v", err)
	}
	spec, err := dom.GetXMLDesc(0)
	if err != nil {
		return fmt.Errorf("reading domain XML: %v", err)
	}
	keepIOThreads := strings.Contains(spec, "<iothreadpin")
	pid, err := findQemuPid(domainName)
	if err != nil {
		return err
	}
	return repinNonVCPUThreads(filepath.Join(procRoot, strconv.Itoa(pid), "task"), cpus, keepIOThreads)
}

func findQemuPid(domainName string) (int, error) {
	var lastErr error
	for _, dir := range qemuPidDirs {
		content, err := os.ReadFile(filepath.Join(dir, domainName+".pid"))
		if err != nil {
			lastErr = err
			continue
		}
		return strconv.Atoi(strings.TrimSpace(string(content)))
	}
	return 0, fmt.Errorf("qemu pid file for %s not found: %v", domainName, lastErr)
}

// repinNonVCPUThreads sets the affinity of every thread under taskDir except vCPU threads
// (pinned by libvirt through vcpupin) and, when keepIOThreads, iothreads (pinned through
// iothreadpin). Threads that exit during the sweep are ignored.
func repinNonVCPUThreads(taskDir string, cpus []int, keepIOThreads bool) error {
	entries, err := os.ReadDir(taskDir)
	if err != nil {
		return err
	}
	var failed []string
	for _, e := range entries {
		tid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		comm, err := os.ReadFile(filepath.Join(taskDir, e.Name(), "comm"))
		if err != nil {
			continue
		}
		name := strings.TrimSpace(string(comm))
		if vcpuThreadComm.MatchString(name) || (keepIOThreads && ioThreadComm.MatchString(name)) {
			continue
		}
		if err := setThreadAffine(tid, cpus); err != nil && err != unix.ESRCH {
			failed = append(failed, fmt.Sprintf("%d(%s): %v", tid, name, err))
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("setting affinity failed for %s", strings.Join(failed, ", "))
	}
	return nil
}
