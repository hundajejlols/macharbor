package backup

import (
	"encoding/json"
	"reflect"
	"testing"
)

func body(t *testing.T, raw string, r renames) object {
	t.Helper()
	c, err := parseContainer([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	b, err := createBody(c, r, "img")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestCreateBodyKeepsTheSettings(t *testing.T) {
	b := body(t, `{"Id":"abcdef0123456789","Name":"/app","Config":{"Image":"x","Hostname":"mine","Env":["A=1"],"MacAddress":"02:00:00:00:00:01"},
		"HostConfig":{"Memory":9007199254740993,"NetworkMode":"bridge","RestartPolicy":{"Name":"always"},"VolumesFrom":["old"]},"Mounts":[],
		"NetworkSettings":{"Networks":{"bridge":{"IPAddress":"192.0.2.2"}}}}`, renames{})
	raw, _ := json.Marshal(b)
	var got object
	json.Unmarshal(raw, &got)
	want := object{"Image": "img", "Hostname": "mine", "Env": []any{"A=1"}, "NetworkingConfig": object{"EndpointsConfig": object{}},
		"HostConfig": object{"Memory": json.Number("9007199254740993"), "NetworkMode": "bridge", "RestartPolicy": object{"Name": "always"}, "Binds": []any{}}}
	wantRaw, _ := json.Marshal(want)
	if string(raw) != string(wantRaw) {
		t.Errorf("got  %s\nwant %s", raw, wantRaw)
	}
}

func TestCreateBodyMounts(t *testing.T) {
	const anon = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	b := body(t, `{"Id":"abc","Name":"/app","Config":{"Volumes":{"/anon":{}}},
		"HostConfig":{"NetworkMode":"bridge","Binds":["/Users/x/cfg:/config:rw,z","db:/db/","/anon2"],
			"Mounts":[{"Type":"volume","Source":"logs","Target":"/logs","VolumeOptions":{"NoCopy":true}},{"Type":"tmpfs","Target":"/tmp"}]},
		"Mounts":[{"Type":"bind","Source":"/Users/x/cfg","Destination":"/config","RW":true},{"Type":"volume","Name":"db","Source":"/v/db","Destination":"/db","RW":true},
			{"Type":"volume","Name":"logs","Source":"/v/logs","Destination":"/logs","RW":true},{"Type":"volume","Name":"`+anon+`","Source":"/v/a","Destination":"/anon","RW":false},
			{"Type":"tmpfs","Destination":"/tmp"}]}`,
		renames{data: map[string]string{"/Users/x/cfg": "/Users/x/cfg-copy", "logs": "logs-copy", anon: "app-copy-data0"}})
	host := b["HostConfig"].(object)
	if want := []any{"/Users/x/cfg-copy:/config:rw,z", "db:/db/", "app-copy-data0:/anon:ro"}; !reflect.DeepEqual(host["Binds"], want) {
		t.Errorf("binds %v", host["Binds"])
	}
	m := host["Mounts"].([]any)
	if m[0].(object)["Source"] != "logs-copy" || m[0].(object)["VolumeOptions"] == nil || m[1].(object)["Type"] != "tmpfs" {
		t.Errorf("mounts %v", m)
	}
}

func TestCreateBodyOnTheNetworkOfAnotherContainer(t *testing.T) {
	b := body(t, `{"Id":"abc","Name":"/app","Config":{"Hostname":"other","ExposedPorts":{"80/tcp":{}}},"HostConfig":{"NetworkMode":"container:old","PidMode":"container:gone"},"Mounts":[]}`,
		renames{ids: map[string]string{"old": "new"}})
	host := b["HostConfig"].(object)
	if host["NetworkMode"] != "container:new" || host["PidMode"] != "container:gone" || b["Hostname"] != nil || b["ExposedPorts"] != nil || b["NetworkingConfig"] != nil {
		t.Errorf("%v", b)
	}
}

func TestCreateBodyOfDamagedSettings(t *testing.T) {
	if _, err := createBody(container{raw: []byte(`{}`)}, renames{}, "img"); err == nil {
		t.Error("no error")
	}
}
