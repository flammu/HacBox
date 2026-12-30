package ssplugin

import (
	"testing"

	"github.com/sagernet/sing-box/transport/sip003"
)

func TestRestlsRecordLimits(t *testing.T) {
	if !validRestlsLengths("16370~3", 16372) || validRestlsLengths("16370?4", 16372) || validRestlsLengths("1,16365", 16364) {
		t.Fatal("TLS record size")
	}
}

func TestRestlsTLS13HintStillAllowsTLS12GCM(t *testing.T) {
	args := sip003.Args{"host": {"test.example"}, "password": {"fixture"}, "restls-script": {"16364"}}
	if _, err := restlsConfig(t.Context(), args); err != nil {
		t.Fatal(err)
	}
	args["restls-script"] = []string{"16365"}
	if _, err := restlsConfig(t.Context(), args); err == nil {
		t.Fatal("unsafe payload accepted")
	}
}
