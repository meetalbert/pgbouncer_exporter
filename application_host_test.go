// Copyright 2020 The Prometheus Authors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
package main

import (
	"log/slog"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/prometheus/client_golang/prometheus"
)

func TestStripApplicationHost(t *testing.T) {
	for _, tc := range []struct {
		name       string
		addr, port any
		want       string
	}{
		{"app - 192.0.2.1:1234", "192.0.2.1", int64(1234), "app"},
		{"app - batch - [2001:db8::1]:42", []byte("2001:db8::1"), []byte("42"), "app - batch"},
		{"app - 192.0.2.1:1234 - 192.0.2.1:1234", "192.0.2.1", "1234", "app - 192.0.2.1:1234"},
		{"app - 192.0.2.1:1234", "192.0.2.2", 1234, "app - 192.0.2.1:1234"},
		{"app - 192.0.2.1:1234", "192.0.2.1", int64(1235), "app - 192.0.2.1:1234"},
		{"app - 192.0.2.1:1234", "192.0.2.1", nil, "app - 192.0.2.1:1234"},
		{"app - 192.0.2.1:1234", nil, "1234", "app - 192.0.2.1:1234"},
		{"app - 192.0.2.1:0", "192.0.2.1", "0", "app - 192.0.2.1:0"},
		{"app - unix(123@host):1", "unix", "1", "app - unix(123@host):1"},
		{"app - jobs:80", "jobs", "80", "app - jobs:80"},
		{" - 192.0.2.1:1234", "192.0.2.1", "1234", " - 192.0.2.1:1234"},
		{"unknown", "192.0.2.1", "1234", "unknown"},
	} {
		if got := stripApplicationHost(tc.name, tc.addr, tc.port); got != tc.want {
			t.Errorf("stripApplicationHost(%q, %v, %v) = %q, want %q", tc.name, tc.addr, tc.port, got, tc.want)
		}
	}
}

func TestClientHostGrouping(t *testing.T) {
	for _, tc := range []struct {
		name            string
		strip, endpoint bool
		groups          int
	}{
		{"default", false, true, 5}, {"enabled", true, true, 4}, {"older schema", true, false, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			cols := []string{"wait_us", "application_name", "database", "user"}
			if tc.endpoint {
				cols = append(cols, "port", "addr")
			}
			rows := sqlmock.NewRows(cols)
			add := func(wait int, app, dbName, user, port string) {
				name := app + " - 192.0.2.1:" + port
				if tc.endpoint {
					rows.AddRow(wait, name, dbName, user, port, "192.0.2.1")
				} else {
					rows.AddRow(wait, name, dbName, user)
				}
			}
			add(10, "api", "db", "u", "1001")
			add(30, "api", "db", "u", "1001")
			add(80, "api", "db", "u", "1002")
			add(20, "api", "db", "other", "1003")
			add(20, "api", "other", "u", "1004")
			add(20, "worker", "db", "u", "1005")
			mock.ExpectQuery("SHOW CLIENTS;").WillReturnRows(rows).RowsWillBeClosed()
			ch := make(chan prometheus.Metric, 12)
			warnings, err := queryShowClientsSnapshot(ch, db, slog.Default(), tc.strip)
			if err != nil || len(warnings) > 0 {
				t.Fatalf("query: %v, warnings: %v", err, warnings)
			}
			close(ch)
			if len(ch) != 2*tc.groups {
				t.Fatalf("got %d metrics, want %d", len(ch), 2*tc.groups)
			}
			var count, mean float64
			for m := range ch {
				v := readMetric(m)
				if mapsEqual(v.labels, labelMap{"database": "db", "user": "u", "application_name": "api"}) {
					if m.Desc() == clientSnapshotCountDesc {
						count = v.value
					}
					if m.Desc() == clientSnapshotAvgWaitMicrosecondsDesc {
						mean = v.value
					}
				}
			}
			if tc.strip && tc.endpoint {
				if count != 3 || mean != 40 {
					t.Errorf("got count %v mean %v, want 3 and 40", count, mean)
				}
			} else if count != 0 || mean != 0 {
				t.Error("unexpected normalization")
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
