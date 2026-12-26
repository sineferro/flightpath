// SPDX-License-Identifier: Apache-2.0

package nvlink

import (
	"errors"
	"testing"

	"github.com/sineferro/flightpath/network"
)

func TestSettings(t *testing.T) {
	c, err := Settings{}.Config("")
	if err != nil {
		t.Fatal(err)
	}
	if c.Address != "127.0.0.1:0" || c.Primary != "" || c.GPUPort.FindStringSubmatch("gpu12-nvlink3")[1] != "12" ||
		c.GPUProcessor.FindStringSubmatch("GPU_12")[1] != "12" {
		t.Errorf("where nothing is said it is %+v", c)
	}
	c, err = Settings{Primary: "sw", GPUPort: `^g(\d)-`, GPUProcessor: `^(\d)$`, MulticastGroups: 4}.Config("")
	if err != nil || c.Primary != "sw" || !c.GPUPort.MatchString("g1-2") || !c.GPUProcessor.MatchString("3") ||
		c.MulticastGroups != 4 {
		t.Errorf("it is %+v, %v", c, err)
	}
	for setting, s := range map[string]Settings{
		"nmxc.cert": {NMXC: NMXCSettings{Cert: "c"}}, "nmxc.clientCA": {NMXC: NMXCSettings{ClientCA: "c"}},
		"nmxc.listen": {NMXC: NMXCSettings{Listen: "0.0.0.0:0"}}, "gpuPort": {GPUPort: "gpu"},
		"gpuProcessor": {GPUProcessor: "("},
	} {
		_, err := s.Config("")
		if of, is := errors.AsType[*network.SettingError](err); !is || of.Setting != setting {
			t.Errorf("%+v: %v, want it of %s", s, err, setting)
		}
		if checked := s.Check(); checked == nil || checked.Error() != err.Error() {
			t.Errorf("%+v: Check gives %v, and Config %v", s, checked, err)
		}
	}
	files := Settings{NMXC: NMXCSettings{Cert: "none", Key: "none", ClientCA: "none", Listen: "0.0.0.0:0"}}
	_, err = files.Config("")
	if of, is := errors.AsType[*network.SettingError](err); files.Check() != nil || !is || of.Setting != "nmxc.cert" {
		t.Errorf("of files that are not there Check gives %v, and Config %v", files.Check(), err)
	}
}
