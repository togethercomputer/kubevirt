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

package sriov

import (
	"context"
	"os"
	"path/filepath"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("network-status file polling", func() {
	var netStatusPath string

	BeforeEach(func() {
		netStatusPath = filepath.Join(GinkgoT().TempDir(), "network-status")
		Expect(os.WriteFile(netStatusPath, nil, 0o600)).To(Succeed())

		origTimeout := networkInfoPollTimeout
		DeferCleanup(func() { networkInfoPollTimeout = origTimeout })
	})

	It("waits past one second for kubelet to populate the file", func() {
		const content = `[{"name":"net1"}]`
		populated := time.AfterFunc(1500*time.Millisecond, func() {
			defer GinkgoRecover()
			Expect(os.WriteFile(netStatusPath, []byte(content), 0o600)).To(Succeed())
		})
		DeferCleanup(populated.Stop)

		data, err := readFileUntilNotEmpty(netStatusPath)

		Expect(err).NotTo(HaveOccurred())
		Expect(string(data)).To(Equal(content))
	})

	It("fails with a deadline error when the file stays empty", func() {
		networkInfoPollTimeout = 300 * time.Millisecond

		data, err := readFileUntilNotEmpty(netStatusPath)

		Expect(err).To(MatchError(context.DeadlineExceeded))
		Expect(isFileEmptyAfterTimeout(err, data)).To(BeTrue())
	})
})
