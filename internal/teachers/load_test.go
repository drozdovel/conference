//go:build callload

// Run only with scripts/check-call-load.sh, which provides a disposable database and SFU.
package teachers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/botassist/conference/internal/config"
	"github.com/botassist/conference/internal/database"
	"github.com/botassist/conference/internal/recording"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/livekit/protocol/livekit"
	"github.com/livekit/protocol/logger"
	lksdk "github.com/livekit/server-sdk-go/v2"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
	"google.golang.org/protobuf/proto"
)

type callProbe struct {
	*Server
	gateway                           *httptest.Server
	creates, checks, removes, resumed atomic.Int64
	unavailable                       atomic.Bool
	deny                              atomic.Bool
	captureSuccess                    atomic.Bool
	listeners                         sync.Map
	delay                             atomic.Int64
	capture                           chan struct{}
	captureReply                      chan struct{}
}

func init() {
	lksdk.SetLogger(logger.GetDiscardLogger())
}

func newCallProbe(t *testing.T) *callProbe {
	t.Helper()

	secret, password := os.Getenv("LIVEKIT_API_SECRET"), os.Getenv("POSTGRES_PASSWORD")
	if secret == "" || password == "" {
		t.Fatal("run scripts/check-call-load.sh")
	}
	db, err := database.Connect(t.Context(), "postgres://postgres:"+password+"@db/postgres?sslmode=disable", 5)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err := database.Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	p := &callProbe{capture: make(chan struct{}, 1)}
	// The stub only models Teachers latency and availability. No external API is called.
	access := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.checks.Add(1)
		if p.unavailable.CompareAndSwap(true, false) {
			w.WriteHeader(503)
			return
		}
		time.Sleep(time.Duration(p.delay.Load()))
		var body struct{ Identities []string }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			w.WriteHeader(400)
			return
		}
		if p.deny.Load() {
			body.Identities = body.Identities[1:]
		}
		_ = json.NewEncoder(w).Encode(body.Identities)
	}))
	t.Cleanup(access.Close)
	target, _ := url.Parse("http://livekit:7880")
	forward := httputil.NewSingleHostReverseProxy(target)
	media := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/CreateRoom"):
			p.creates.Add(1)
		case strings.HasSuffix(r.URL.Path, "/RemoveParticipant"):
			p.removes.Add(1)
		case strings.HasSuffix(r.URL.Path, "/StopEgress") && p.captureSuccess.Load():
			w.Header().Set("Content-Type", "application/protobuf")
			w.WriteHeader(http.StatusOK)
			return
		case strings.HasSuffix(r.URL.Path, "/StartTrackEgress"):
			if p.captureSuccess.Load() {
				if p.captureReply != nil {
					p.capture <- struct{}{}
					select {
					case <-p.captureReply:
					case <-r.Context().Done():
						return
					}
				}
				w.Header().Set("Content-Type", "application/protobuf")
				data, err := proto.Marshal(&livekit.EgressInfo{EgressId: "EG_" + uuid.NewString()})
				if err != nil {
					t.Error(err)
				}
				_, _ = w.Write(data)
				return
			}
			p.capture <- struct{}{}
			time.Sleep(3 * time.Second)
			w.WriteHeader(503)
			return
		}
		forward.ServeHTTP(w, r)
	}))
	t.Cleanup(media.Close)
	p.gateway = httptest.NewUnstartedServer(nil)
	cfg := config.Config{TeachersCallToken: uuid.NewString(), TeachersCallWebhookURL: access.URL, TeachersCallWebhookToken: uuid.NewString(),
		LiveKit: config.LiveKitConfig{APIURL: media.URL, APIKey: "probe", APISecret: secret, WSURL: "ws://" + p.gateway.Listener.Addr().String()},
		Room:    config.RoomConfig{MaxParticipants: 50, EmptyTimeout: 300, DepartureTimeout: 20}}
	p.Server = New(cfg, db, nil, slog.Default())
	p.gateway.Config.Handler = p.Handler()
	p.gateway.Start()
	t.Cleanup(p.gateway.Close)
	deadline := time.Now().Add(12 * time.Second)
	for {
		if _, err := p.lk.ListRooms(t.Context()); err == nil {
			break
		} else if time.Now().After(deadline) {
			t.Fatal(err)
		}
		time.Sleep(200 * time.Millisecond)
	}
	return p
}

func TestCallLoadFinishCapture(t *testing.T) {
	p := newCallProbe(t)
	p.captureReply = make(chan struct{})
	p.captureSuccess.Store(true)
	id := p.room(t)
	room := p.roomPrefix + id.String()
	if _, err := p.changeRecording(t.Context(), id, "audio"); err != nil {
		t.Fatal(err)
	}
	active, err := recording.NewRepository(p.db).ActiveSessionByRoom(t.Context(), room)
	if err != nil {
		t.Fatal(err)
	}
	drain := p.RunWorkers(t.Context(), p.db)
	defer drain()
	time.Sleep(3600 * time.Millisecond)
	track := &livekit.TrackInfo{Sid: "TR_" + uuid.NewString(), Type: livekit.TrackType_AUDIO, Source: livekit.TrackSource_MICROPHONE}
	if err := p.capturePublishedTrack(t.Context(), room, &livekit.ParticipantInfo{Identity: "account:" + uuid.NewString()}, track); err != nil {
		t.Fatal(err)
	}
	select {
	case <-p.capture:
	case <-time.After(1500 * time.Millisecond):
		t.Fatal("idle capture workers did not pick up a new track")
	}

	finished := make(chan error, 1)
	go func() { finished <- p.finishIfEmpty(t.Context(), room) }()
	deadline := time.Now().Add(3 * time.Second)
	for {
		var archived, closed bool
		err := p.db.QueryRow(t.Context(), `SELECT r.status='archived', rec.status<>'active'
			FROM rooms r JOIN recording_sessions rec ON rec.room_id=r.id WHERE rec.id=$1`, active.ID).Scan(&archived, &closed)
		if err != nil || closed {
			t.Fatalf("recording ended before the capture could register: %v", err)
		}
		if archived {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("room was not archived")
		}
		time.Sleep(25 * time.Millisecond)
	}
	close(p.captureReply)
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
	files, err := recording.NewRepository(p.db).FilesBySession(t.Context(), active.ID)
	if err != nil || len(files) != 1 || files[0].TrackSID != track.Sid {
		t.Fatalf("expected the in-flight capture in the archive, got %v: %v", files, err)
	}
}

func (p *callProbe) room(t *testing.T) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if status, err := p.provision(t.Context(), id, "off"); err != nil || status != "active" {
		t.Fatalf("provision %s: %v", status, err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = p.lk.DeleteRoom(ctx, p.roomPrefix+id.String())
	})
	return id
}

func (p *callProbe) join(ctx context.Context, id uuid.UUID) (*lksdk.Room, error) {
	body, _ := json.Marshal(map[string]string{"identity": "account:" + uuid.NewString(), "name": "probe"})
	req, err := http.NewRequestWithContext(ctx, "POST", p.gateway.URL+"/api/v1/calls/"+id.String()+"/join", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+p.cfg.TeachersCallToken)
	resp, err := p.gateway.Client().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("join HTTP %d", resp.StatusCode)
	}
	var join struct{ Token, URL string }
	if err := json.NewDecoder(resp.Body).Decode(&join); err != nil {
		return nil, err
	}
	cb := lksdk.NewRoomCallback()
	var firstReconnect sync.Once
	cb.OnReconnected = func() { firstReconnect.Do(func() { p.resumed.Add(1) }) }
	cb.OnTrackSubscribed = func(track *webrtc.TrackRemote, _ *lksdk.RemoteTrackPublication, _ *lksdk.RemoteParticipant) {
		go func() {
			for {
				if _, _, err := track.ReadRTP(); err != nil {
					return
				}
				p.listeners.Store(cb, time.Now())
			}
		}()
	}
	return lksdk.ConnectToRoomWithToken(join.URL, join.Token, cb, lksdk.WithLogger(logger.GetDiscardLogger()), lksdk.WithAutoSubscribe(true), lksdk.WithConnectTimeout(15*time.Second))
}

// Send one synthetic Opus packet every 20 ms per room. Count clients receiving
// RTP after a given instant, including after a signaling reconnect.
func streamAudio(t *testing.T, publishers []*lksdk.Room) func() {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	for _, room := range publishers {
		track, err := lksdk.NewLocalSampleTrack(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus, ClockRate: 48000, Channels: 2})
		if err != nil {
			t.Fatal(err)
		}
		_, err = room.LocalParticipant.PublishTrack(track, &lksdk.TrackPublicationOptions{Name: "probe", Source: livekit.TrackSource_MICROPHONE, DisableDTX: true})
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			tick := time.NewTicker(20 * time.Millisecond)
			defer tick.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-tick.C:
					if err := track.WriteSample(media.Sample{Data: []byte{0xf8, 0xff, 0xfe}, Duration: 20 * time.Millisecond}, nil); err != nil {
						return
					}
				}
			}
		}()
	}
	return cancel
}

func (p *callProbe) checkAudio(t *testing.T, expected int) {
	t.Helper()
	start := time.Now()
	for {
		heard := 0
		p.listeners.Range(func(_, last any) bool {
			if last.(time.Time).After(start) {
				heard++
			}
			return true
		})
		if heard == expected {
			t.Logf("RTP received by %d/%d listeners", heard, expected)
			return
		}
		if time.Since(start) > 5*time.Second {
			t.Errorf("RTP received by %d/%d listeners", heard, expected)
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func TestCallLoadGateway(t *testing.T) {
	for _, shape := range []struct{ rooms, size int }{{1, 50}, {10, 10}, {20, 10}} {
		t.Run(fmt.Sprintf("%dx%d", shape.rooms, shape.size), func(t *testing.T) {
			runGatewayLoad(t, shape.rooms, shape.size)
		})
	}
}

func runGatewayLoad(t *testing.T, rooms, size int) {
	p := newCallProbe(t)
	ids := make([]uuid.UUID, rooms)
	for i := range ids {
		ids[i] = p.room(t)
	}
	p.creates.Store(0)
	p.delay.Store(int64(50 * time.Millisecond))
	clients := make([]*lksdk.Room, rooms*size)
	elapsed := make([]time.Duration, len(clients))
	defer func() {
		for _, room := range clients {
			if room != nil {
				room.Disconnect()
			}
		}
	}()
	var wg sync.WaitGroup
	start := time.Now()
	for i := range clients {
		wg.Go(func() {
			room, err := p.join(t.Context(), ids[i%rooms])
			elapsed[i] = time.Since(start)
			if err != nil {
				t.Errorf("client %d: %v", i, err)
				return
			}
			clients[i] = room
		})
	}
	wg.Wait()
	slices.Sort(elapsed)
	connected := 0
	for _, c := range clients {
		if c != nil && c.ConnectionState() == lksdk.ConnectionStateConnected {
			connected++
		}
	}
	t.Logf("connected=%d/%d join p95=%v CreateRoom=%d access HTTP=%d", connected, len(clients), elapsed[(len(elapsed)*95+99)/100-1], p.creates.Load(), p.checks.Load())
	if connected != len(clients) {
		t.FailNow()
	}
	stop := streamAudio(t, clients[:rooms])
	defer stop()
	p.checkAudio(t, len(clients)-rooms)
	// ListRooms counters in Redis can trail the WebRTC join.
	deadline := time.Now().Add(15 * time.Second)
	for {
		snapshot, err := p.lk.ListRooms(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		active := 0
		for _, room := range snapshot {
			if int(room.NumParticipants) == size {
				active++
			}
		}
		if active == rooms {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("only %d/%d rooms have %d participants in ListRooms", active, rooms, size)
		}
		time.Sleep(250 * time.Millisecond)
	}
	for _, latency := range []time.Duration{50 * time.Millisecond, 550 * time.Millisecond} {
		p.delay.Store(int64(latency))
		p.checks.Store(0)
		started := time.Now()
		if err := p.recheckRooms(t.Context()); err != nil {
			t.Fatal(err)
		}
		if time.Since(started) >= 5*time.Second {
			t.Error("sweep exceeded access interval")
		}
		t.Logf("sweep dependency=%v rooms=%d checks=%d elapsed=%v", latency, rooms, p.checks.Load(), time.Since(started))
	}
	p.delay.Store(int64(50 * time.Millisecond))
	p.checks.Store(0)
	start = time.Now()
	for _, c := range clients {
		c.Simulate(lksdk.SimulateSignalReconnect)
	}
	for p.resumed.Load() < int64(len(clients)) && time.Since(start) < 20*time.Second {
		time.Sleep(50 * time.Millisecond)
	}
	t.Logf("signal reconnects=%d/%d access HTTP=%d elapsed=%v", p.resumed.Load(), len(clients), p.checks.Load(), time.Since(start))
	if p.resumed.Load() < int64(len(clients)) {
		t.Error("some clients did not recover signaling")
	}
	p.checkAudio(t, len(clients)-rooms)
	room := p.roomPrefix + ids[0].String()
	before, err := p.lk.ListParticipants(t.Context(), room)
	if err != nil {
		t.Fatal(err)
	}
	if len(before) != size {
		t.Fatalf("expected %d participants, got %d", size, len(before))
	}
	p.unavailable.Store(true)
	if err := p.recheckRoom(t.Context(), room, ids[0].String(), ""); err != nil {
		t.Fatal(err)
	}
	p.unavailable.Store(false)
	time.Sleep(500 * time.Millisecond)
	after, err := p.lk.ListParticipants(t.Context(), room)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("one access HTTP 503: before=%d RemoveParticipant=%d after=%d", len(before), p.removes.Load(), len(after))
	if len(after) != size {
		t.Error("membership changed after transient failure")
	}
	p.deny.Store(true)
	if err := p.recheckRoom(t.Context(), room, ids[0].String(), ""); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	final, err := p.lk.ListParticipants(t.Context(), room)
	if err != nil || len(final) != size-1 {
		t.Errorf("unexpected final count=%d, error %v", len(final), err)
	}
	t.Logf("explicit revoke 1 user: final=%d removals=%d", len(final), p.removes.Load())
}

func TestCallLoadCapture(t *testing.T) {
	p := newCallProbe(t)
	id := p.room(t)
	other := p.room(t)
	observer, err := pgx.Connect(t.Context(), p.db.Config().ConnString())
	if err != nil {
		t.Fatal(err)
	}
	defer observer.Close(context.Background())
	if _, err := p.changeRecording(t.Context(), id, "audio"); err != nil {
		t.Fatal(err)
	}
	event := func() error {
		return p.handleMediaEvent(t.Context(), &livekit.WebhookEvent{Event: "track_published", Room: &livekit.Room{Name: p.roomPrefix + id.String()},
			Participant: &livekit.ParticipantInfo{Identity: "account:" + uuid.NewString(), Name: "probe"},
			Track:       &livekit.TrackInfo{Sid: "TR_" + uuid.NewString(), Type: livekit.TrackType_AUDIO, Source: livekit.TrackSource_MICROPHONE}})
	}
	if err := event(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 5)
	go func() { _, err := p.captureNext(t.Context()); done <- err }()
	select {
	case <-p.capture:
	case err := <-done:
		t.Fatalf("no capture call: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("missing capture request")
	}
	for range 4 {
		go func() { done <- event() }()
	}
	time.Sleep(200 * time.Millisecond)
	var idle, locked int
	if err := observer.QueryRow(t.Context(), `SELECT count(*) FILTER(WHERE state='idle in transaction'),count(*) FILTER(WHERE wait_event_type='Lock') FROM pg_stat_activity WHERE datname=current_database() AND pid<>pg_backend_pid()`).Scan(&idle, &locked); err != nil {
		t.Fatal(err)
	}
	if idle != 0 || locked != 0 || p.db.Stat().AcquiredConns() >= p.db.Stat().MaxConns() {
		t.Error("capture exhausted pool or held locks")
	}
	t.Logf("delayed Egress: acquired %d/%d idle in transaction=%d lock wait=%d", p.db.Stat().AcquiredConns(), p.db.Stat().MaxConns(), idle, locked)
	var wg sync.WaitGroup
	for _, path := range []string{"/readyz", "/healthz"} {
		wg.Go(func() {
			start := time.Now()
			resp, err := p.gateway.Client().Get(p.gateway.URL + path)
			if err != nil {
				t.Error(err)
				return
			}
			_ = resp.Body.Close()
			if resp.StatusCode != 204 || time.Since(start) >= time.Second {
				t.Errorf("%s unavailable during capture", path)
			}
			t.Logf("%s status=%d elapsed=%v", path, resp.StatusCode, time.Since(start))
		})
	}
	start := time.Now()
	client, err := p.join(t.Context(), other)
	if err != nil {
		t.Error(err)
	} else {
		if time.Since(start) >= 2*time.Second {
			t.Error("capture blocked other room")
		}
		t.Logf("other room join=%v", time.Since(start))
		client.Disconnect()
	}
	wg.Wait()
	for range 5 {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}

	// Reclaim after a failed start. A duplicate publication must not create another file.
	p.captureSuccess.Store(true)
	if _, err := p.db.Exec(t.Context(), `UPDATE teachers_track_jobs SET retry_at=now() WHERE completed_at IS NULL`); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		if found, err := p.captureNext(t.Context()); err != nil || !found {
			t.Fatalf("retry %d: found=%v err=%v", i, found, err)
		}
	}
	repo := recording.NewRepository(p.db)
	active, err := repo.ActiveSessionByRoom(t.Context(), p.roomPrefix+id.String())
	if err != nil {
		t.Fatal(err)
	}
	files, err := repo.FilesBySession(t.Context(), active.ID)
	if err != nil || len(files) != 5 {
		var failure string
		_ = p.db.QueryRow(t.Context(), `SELECT error FROM teachers_track_jobs WHERE error IS NOT NULL LIMIT 1`).Scan(&failure)
		t.Fatalf("registered %d/5 captures: %v, job error: %s", len(files), err, failure)
	}
	if found, err := p.captureNext(t.Context()); err != nil || found {
		t.Fatalf("duplicate job: %v %v", found, err)
	}
	var meeting uuid.UUID
	if err := p.db.QueryRow(t.Context(), "SELECT room_session_id FROM recording_sessions WHERE id=$1", active.ID).Scan(&meeting); err != nil {
		t.Fatal(err)
	}
	ready, pending, err := repo.CaptureCounts(t.Context(), meeting, []string{"participant_audio"})
	if err != nil || ready != 0 || !pending {
		t.Fatalf("capture readiness %d %v %v", ready, pending, err)
	}
	if _, err := p.changeRecording(t.Context(), id, "off"); err != nil {
		t.Fatal(err)
	}
	if !p.claimScan(t.Context(), "maintenance", 55) || p.claimScan(t.Context(), "maintenance", 55) {
		t.Error("duplicate maintenance lease")
	}
	if _, err := repo.UnfinishedFilesBefore(t.Context(), time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
}
