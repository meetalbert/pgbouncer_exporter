package main

import (
	"database/sql/driver"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	"log/slog"
	"strings"
	"testing"
)

func TestPreparedStatementRateColumns(t *testing.T) {
	for _, tc := range []struct {
		name    string
		columns []string
		values  []int64
	}{
		{"pgbouncer", []string{"avg_client_parse_count", "avg_server_parse_count", "avg_bind_count"}, []int64{7, 3, 42}},
		{"legacy", []string{"server_parse_count", "bind_count", "client_parse_count"}, []int64{3, 42, 7}},
		{"both", []string{"bind_count", "avg_client_parse_count", "avg_server_parse_count", "avg_bind_count", "server_parse_count", "client_parse_count"}, []int64{99, 7, 3, 42, 98, 97}},
		{"mixed", []string{"avg_bind_count", "client_parse_count", "server_parse_count", "avg_future_count"}, []int64{42, 7, 3, 62}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, m, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			rows := sqlmock.NewRows(append([]string{"database"}, tc.columns...))
			vals := []driver.Value{"lab"}
			for _, v := range tc.values {
				vals = append(vals, v)
			}
			rows.AddRow(vals...)
			m.ExpectQuery("SHOW stats_averages;").WillReturnRows(rows)
			ch := make(chan prometheus.Metric, 16)
			log := slog.Default()
			errs, err := queryNamespaceMapping(ch, db, "stats_averages", makeDescMap(metricMaps, namespace, log)["stats_averages"], log)
			if err != nil || len(errs) != 0 {
				t.Fatalf("%v %v", err, errs)
			}
			close(ch)
			want := map[string]float64{"client_parses_per_second": 7, "server_parses_per_second": 3, "binds_per_second": 42}
			for metric := range ch {
				r := readMetric(metric)
				found := false
				for name, v := range want {
					if strings.Contains(metric.Desc().String(), "pgbouncer_stats_averages_"+name+"\"") {
						if r.value != v || r.metricType != dto.MetricType_GAUGE || r.labels["database"] != "lab" {
							t.Errorf("%s got %+v", name, r)
						}
						delete(want, name)
						found = true
						break
					}
				}
				if !found {
					t.Errorf("unexpected or duplicate metric %s", metric.Desc())
				}
			}
			if len(want) > 0 {
				t.Errorf("missing metrics %v", want)
			}
		})
	}
}
