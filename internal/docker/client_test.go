package docker

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func encodeDockerFrame(stream byte, payload string) []byte {
	var buf bytes.Buffer
	header := [8]byte{stream, 0, 0, 0}
	binary.BigEndian.PutUint32(header[4:8], uint32(len(payload)))
	buf.Write(header[:])
	buf.WriteString(payload)
	return buf.Bytes()
}

func TestUnixClient_ListInspectActionsLogsEvents(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /containers/json", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[
			{"Id":"222222222222aaaa","Names":["/z-stopped"],"Image":"alpine","State":"exited","Status":"Exited (0)","Created":100,"Ports":[],"NetworkSettings":{"Networks":{"ops_net":{}}}},
			{"Id":"111111111111bbbb","Names":["/a-nginx"],"Image":"nginx:alpine","State":"running","Status":"Up 2h","Created":200,"Ports":[{"PrivatePort":80,"PublicPort":8080,"Type":"tcp"}],"NetworkSettings":{"Networks":{"edge":{},"app_net":{}}}}
		]`))
	})
	mux.HandleFunc("GET /containers/111111111111bbbb/json", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{
			"Id":"111111111111bbbb",
			"Name":"/a-nginx",
			"Created":"2026-01-01T00:00:00Z",
			"RestartCount":2,
			"State":{"Status":"running","Running":true,"OOMKilled":false,"ExitCode":0,"StartedAt":"2026-01-01T00:00:01Z","Health":{"Status":"healthy"}},
			"Config":{"Image":"nginx:alpine","Tty":false,"Labels":{"com.docker.compose.project":"infra","com.docker.compose.service":"nginx"}},
			"HostConfig":{"Memory":134217728},
			"NetworkSettings":{"Networks":{"edge":{},"app_net":{}}}
		}`))
	})
	mux.HandleFunc("GET /containers/111111111111bbbb/stats", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{
			"cpu_stats":{"cpu_usage":{"total_usage":300000000},"system_cpu_usage":2000000000,"online_cpus":2},
			"precpu_stats":{"cpu_usage":{"total_usage":200000000},"system_cpu_usage":1000000000},
			"memory_stats":{"usage":62914560,"limit":134217728,"stats":{"inactive_file":10485760}}
		}`))
	})
	mux.HandleFunc("POST /containers/111111111111bbbb/restart", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /containers/111111111111bbbb/start", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotModified)
	})
	mux.HandleFunc("POST /containers/missing/stop", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})
	mux.HandleFunc("GET /containers/111111111111bbbb/logs", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(encodeDockerFrame(1, "2026-12-08T12:00:00.123456789Z server started\n"))
		_, _ = w.Write(encodeDockerFrame(2, "2026-12-08T12:00:01.000000000Z upstream timeout\n"))
	})
	mux.HandleFunc("GET /events", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"Action":"die","time":1700000000,"Actor":{"ID":"111111111111bbbb","Attributes":{"name":"a-nginx","image":"nginx:alpine","exitCode":"137"}}}` + "\n"))
	})

	ts := httptest.NewServer(mux)
	defer ts.Close()

	client := newClientWithHTTP(ts.URL, ts.Client(), ts.Client())
	ctx := context.Background()

	// List
	list, err := client.ListContainers(ctx)
	if err != nil {
		t.Fatalf("ListContainers: %v", err)
	}
	if len(list) != 2 || list[0].Name != "a-nginx" || list[0].Ports[0] != "8080->80/tcp" {
		t.Fatalf("unexpected list: %+v", list)
	}
	if len(list[0].Networks) != 2 || list[0].Networks[0] != "app_net" || list[0].Networks[1] != "edge" {
		t.Fatalf("unexpected list networks: %+v", list[0].Networks)
	}

	// Inspect
	detail, err := client.InspectContainer(ctx, "111111111111bbbb")
	if err != nil {
		t.Fatalf("InspectContainer: %v", err)
	}
	if detail.RestartCount != 2 || detail.Health != "healthy" || detail.ComposeProject != "infra" {
		t.Fatalf("unexpected detail: %+v", detail)
	}
	if len(detail.Networks) != 2 || detail.Networks[0] != "app_net" || detail.Networks[1] != "edge" {
		t.Fatalf("unexpected detail networks: %+v", detail.Networks)
	}

	// Stats: cpuDelta=1e8, sysDelta=1e9, cpus=2 -> 20.0%; mem=60MiB-10MiB=50MiB / 128MiB
	st, err := client.ContainerStats(ctx, "111111111111bbbb")
	if err != nil {
		t.Fatalf("ContainerStats: %v", err)
	}
	if st.CPUPercent != 20.0 || st.MemUsage != 50*1024*1024 {
		t.Fatalf("unexpected container stats: %+v", st)
	}

	// Actions
	if err := client.RestartContainer(ctx, "111111111111bbbb"); err != nil {
		t.Fatalf("RestartContainer: %v", err)
	}
	if err := client.StartContainer(ctx, "111111111111bbbb"); err != nil {
		t.Fatalf("StartContainer (304): %v", err)
	}
	if err := client.StopContainer(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
	if err := client.StopContainer(ctx, "../escape"); !errors.Is(err, ErrInvalidID) {
		t.Fatalf("expected ErrInvalidID, got %v", err)
	}

	// Multiplexed logs
	linesCh, errCh := client.StreamLogs(ctx, "111111111111bbbb", 10, false)
	var got []LogLine
	for line := range linesCh {
		got = append(got, line)
	}
	if err := <-errCh; err != nil {
		t.Fatalf("StreamLogs err: %v", err)
	}
	if len(got) != 2 || got[0].Stream != "stdout" || got[0].Message != "server started" || got[1].Stream != "stderr" {
		t.Fatalf("unexpected logs: %+v", got)
	}

	// Events
	evCh, evErrCh := client.WatchEvents(ctx)
	ev := <-evCh
	if ev.Action != "die" || ev.ContainerName != "a-nginx" || ev.ExitCode != "137" {
		t.Fatalf("unexpected event: %+v", ev)
	}
	if err := <-evErrCh; err != nil {
		t.Fatalf("WatchEvents err: %v", err)
	}
}

func TestMockClient_StateTransitionsAndEvents(t *testing.T) {
	m := NewMockClient()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	evCh, _ := m.WatchEvents(ctx)

	list, err := m.ListContainers(ctx)
	if err != nil || len(list) == 0 {
		t.Fatalf("expected mock containers, got len=%d err=%v", len(list), err)
	}

	id := list[0].ID
	if err := m.StopContainer(ctx, id); err != nil {
		t.Fatalf("StopContainer: %v", err)
	}
	select {
	case ev := <-evCh:
		if ev.Action != "stop" || ev.ContainerID != id {
			t.Fatalf("unexpected event: %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatal("expected stop event")
	}

	detail, err := m.InspectContainer(ctx, id)
	if err != nil || detail.State != "exited" {
		t.Fatalf("expected exited state, got %+v err=%v", detail, err)
	}

	linesCh, errCh := m.StreamLogs(ctx, id, 3, false)
	count := 0
	for range linesCh {
		count++
	}
	if err := <-errCh; err != nil {
		t.Fatalf("mock logs err: %v", err)
	}
	if count != 3 {
		t.Fatalf("expected 3 mock log lines, got %d", count)
	}
}
