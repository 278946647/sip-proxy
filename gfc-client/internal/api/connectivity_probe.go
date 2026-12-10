package api

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
)

// 线路丢包/延迟秒级采集（自研 ICMP 探针）。
//
// 设计要点（与用户对齐）：
//   - 每个启用节点每秒发送 5 个 ICMP echo（200ms 一个），按秒聚合出丢包率/平均延迟。
//   - 1s 原始点写入 /tmp（tmpfs，保留 6h，接受重启丢失）；单条定长 8 字节。
//   - 每分钟聚合一次写入 /gfc-client/data（保留 24h），重启后仍可回看。
//   - 单盒子最多同时采集 5 个节点；未启用节点不产生探针流量。
const (
	probeRawRetention    = 12 * time.Hour
	probeAggRetention    = 24 * time.Hour
	probePacketsPerSec   = 5
	probeMaxEnabledNodes = 5
	probeSampleEvery     = 1 * time.Second
	probeSendEvery       = 200 * time.Millisecond
	probeRawDir          = "/tmp/gfc-conn"
	probeRawCap          = int(probeRawRetention / time.Second) // 21600
	probeAggCap          = int(probeAggRetention / time.Minute) // 1440
	probeMaxPoints       = 600
	probeHistoryFile     = "connectivity-history.json"
	probeCollectorFile   = "health-collect.json"
)

// probeSample 是统一的最小采样单元（raw 与 1min 聚合共用）。
type probeSample struct {
	At        int64   `json:"at"` // Unix 秒
	LatencyMS int     `json:"latency_ms"`
	LossRate  float64 `json:"loss_rate"`
	OK        bool    `json:"ok"`
}

// rawRing 保存某节点的 1s 原始环形缓冲，并异步落盘到 /tmp。
type rawRing struct {
	samples []probeSample
	file    string
}

type pendingSend struct {
	targetID string
	sentAt   time.Time
}

type probeTarget struct {
	ID     string
	Name   string
	IP     net.IP
	sent   int
	recv   int
	rttSum time.Duration
}

type minuteAcc struct {
	count   int
	lossSum float64
	latSum  int64
	latN    int
	okN     int
}

type aggFile struct {
	Nodes     map[string][]probeSample `json:"nodes"`
	UpdatedAt string                   `json:"updated_at"`
}

var (
	probeMu       sync.Mutex
	probeEtcDir   string
	probeMode     string // icmp | exec | ""
	probeCfg      collectorConfig
	probeRings    = map[string]*rawRing{}
	probeAgg      = map[string][]probeSample{}
	probeAcc      = map[string]*minuteAcc{}
	probeMinute   int64
	probeAggDirty bool

	probeConn    *icmp.PacketConn
	probeICMPID  int
	probeSeq     uint32
	probeTargets = map[string]*probeTarget{}
	probeAddrs   = map[string]string{}
	probePending = map[uint32]*pendingSend{}
)

// startICMPProbe 打开原始 ICMP 套接字并启动回包读取协程。需要 root（gfc-api 以 root 运行）。
func startICMPProbe() error {
	conn, err := icmp.ListenPacket("ip4:icmp", "0.0.0.0")
	if err != nil {
		return err
	}
	probeMu.Lock()
	probeConn = conn
	probeICMPID = os.Getpid() & 0xffff
	probePending = map[uint32]*pendingSend{}
	probeMu.Unlock()
	go readProbeReplies()
	return nil
}

// icmpPayload 去掉可能存在的 IPv4 头，返回 ICMP 消息体。
func icmpPayload(data []byte) []byte {
	if len(data) >= 20 && data[0]>>4 == 4 {
		if ihl := int(data[0]&0x0f) * 4; ihl >= 20 && ihl < len(data) {
			return data[ihl:]
		}
	}
	return data
}

func readProbeReplies() {
	buf := make([]byte, 1500)
	for {
		n, peer, err := probeConn.ReadFrom(buf)
		if err != nil {
			if strings.Contains(err.Error(), "closed") {
				return
			}
			continue
		}
		msg, err := icmp.ParseMessage(1, icmpPayload(buf[:n])) // protocol 1 = ICMP for IPv4
		if err != nil {
			continue
		}
		if msg.Type != ipv4.ICMPTypeEchoReply {
			continue
		}
		echo, ok := msg.Body.(*icmp.Echo)
		if !ok {
			continue
		}
		now := time.Now()
		key := uint32(echo.Seq) & 0xffff
		probeMu.Lock()
		p := probePending[key]
		if p != nil {
			delete(probePending, key)
			if t := probeTargets[p.targetID]; t != nil {
				if ipa, ok := peer.(*net.IPAddr); !ok || t.IP == nil || ipa.IP.Equal(t.IP) {
					t.recv++
					t.rttSum += now.Sub(p.sentAt)
				}
			}
		}
		probeMu.Unlock()
	}
}

// probeSendTick 每 200ms 给所有启用节点各发一个 echo。
func (s *Server) probeSendTick() {
	probeMu.Lock()
	defer probeMu.Unlock()
	if probeConn == nil || probeCfg.Paused || len(probeTargets) == 0 {
		return
	}
	for _, t := range probeTargets {
		if t.IP == nil {
			continue
		}
		seq := probeSeq
		probeSeq++
		msg := icmp.Message{
			Type: ipv4.ICMPTypeEcho,
			Code: 0,
			Body: &icmp.Echo{
				ID:   probeICMPID,
				Seq:  int(seq & 0xffff),
				Data: []byte("gfcprobe"),
			},
		}
		b, err := msg.Marshal(nil)
		if err != nil {
			continue
		}
		if _, err := probeConn.WriteTo(b, &net.IPAddr{IP: t.IP}); err != nil {
			continue
		}
		t.sent++
		probePending[seq&0xffff] = &pendingSend{targetID: t.ID, sentAt: time.Now()}
	}
}

// probeSnapshotTick 每秒把本秒累计的收发统计落成一个原始样本，并并入分钟聚合。
func (s *Server) probeSnapshotTick() {
	now := time.Now()
	nowSec := now.Unix()

	probeMu.Lock()
	if probeCfg.Paused {
		for _, t := range probeTargets {
			t.sent, t.recv, t.rttSum = 0, 0, 0
		}
		probePending = map[uint32]*pendingSend{}
		probeMu.Unlock()
		return
	}
	samples := make(map[string]probeSample, len(probeTargets))
	for id, t := range probeTargets {
		sent, recv, rttSum := t.sent, t.recv, t.rttSum
		t.sent, t.recv, t.rttSum = 0, 0, 0
		if sent == 0 {
			continue
		}
		loss := float64(sent-recv) / float64(sent) * 100
		if loss < 0 {
			loss = 0
		}
		lat := 0
		if recv > 0 {
			lat = int((rttSum / time.Duration(recv)) / time.Millisecond)
		}
		samples[id] = probeSample{At: nowSec, LatencyMS: lat, LossRate: loss, OK: recv > 0}
	}
	for k, p := range probePending {
		if now.Sub(p.sentAt) > 3*time.Second {
			delete(probePending, k)
		}
	}
	probeMu.Unlock()

	for id, sm := range samples {
		appendRawSample(id, sm)
		accumulateMinute(id, sm, now)
	}
}

func accumulateMinute(id string, sm probeSample, now time.Time) {
	minute := now.Unix() / 60
	probeMu.Lock()
	defer probeMu.Unlock()
	if probeMinute == 0 {
		probeMinute = minute
	}
	if minute != probeMinute {
		finalizeMinuteLocked(probeMinute)
		probeMinute = minute
	}
	acc := probeAcc[id]
	if acc == nil {
		acc = &minuteAcc{}
		probeAcc[id] = acc
	}
	acc.count++
	acc.lossSum += sm.LossRate
	if sm.OK {
		acc.okN++
		acc.latSum += int64(sm.LatencyMS)
		acc.latN++
	}
}

func finalizeMinuteLocked(minute int64) {
	if len(probeAcc) == 0 {
		return
	}
	cutoff := time.Now().Add(-probeAggRetention).Unix()
	for id, acc := range probeAcc {
		if acc.count == 0 {
			continue
		}
		lat := 0
		if acc.latN > 0 {
			lat = int(acc.latSum / int64(acc.latN))
		}
		sm := probeSample{
			At:        minute * 60,
			LatencyMS: lat,
			LossRate:  acc.lossSum / float64(acc.count),
			OK:        acc.okN > 0,
		}
		list := append(probeAgg[id], sm)
		out := list[:0]
		for _, x := range list {
			if x.At >= cutoff {
				out = append(out, x)
			}
		}
		if len(out) > probeAggCap {
			out = out[len(out)-probeAggCap:]
		}
		probeAgg[id] = out
	}
	probeAcc = map[string]*minuteAcc{}
	probeAggDirty = true
}

func appendRawSample(id string, sm probeSample) {
	probeMu.Lock()
	defer probeMu.Unlock()
	r := probeRingLocked(id)
	r.samples = append(r.samples, sm)
	cutoff := time.Now().Add(-probeRawRetention).Unix()
	if len(r.samples) > 0 && r.samples[0].At < cutoff {
		out := r.samples[:0]
		for _, x := range r.samples {
			if x.At >= cutoff {
				out = append(out, x)
			}
		}
		r.samples = out
	}
	if len(r.samples) > probeRawCap+5 {
		r.samples = r.samples[len(r.samples)-probeRawCap:]
	}
	appendRawFile(r, sm)
}

func probeRingLocked(id string) *rawRing {
	if r := probeRings[id]; r != nil {
		return r
	}
	file := ""
	if probeRawDir != "" {
		file = filepath.Join(probeRawDir, safeNodeFileName(id)+".bin")
	}
	r := &rawRing{file: file}
	if file != "" {
		r.samples = loadRawFile(file)
	}
	probeRings[id] = r
	return r
}

func encodeRawSample(buf []byte, s probeSample) {
	binary.LittleEndian.PutUint32(buf[0:4], uint32(s.At))
	lat := uint16(0xffff)
	if s.LatencyMS > 0 && s.LatencyMS < 0xffff {
		lat = uint16(s.LatencyMS)
	}
	binary.LittleEndian.PutUint16(buf[4:6], lat)
	v := int(s.LossRate + 0.5)
	if v < 0 {
		v = 0
	}
	if v > 100 {
		v = 100
	}
	buf[6] = byte(v)
	var flags byte
	if s.OK {
		flags |= 1
	}
	buf[7] = flags
}

func decodeRawSample(buf []byte) probeSample {
	at := int64(binary.LittleEndian.Uint32(buf[0:4]))
	lat := int(binary.LittleEndian.Uint16(buf[4:6]))
	if lat == 0xffff {
		lat = 0
	}
	return probeSample{
		At:        at,
		LatencyMS: lat,
		LossRate:  float64(buf[6]),
		OK:        buf[7]&1 == 1,
	}
}

func appendRawFile(r *rawRing, sm probeSample) {
	if r.file == "" {
		return
	}
	_ = os.MkdirAll(filepath.Dir(r.file), 0o755)
	f, err := os.OpenFile(r.file, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	var buf [8]byte
	encodeRawSample(buf[:], sm)
	_, _ = f.Write(buf[:])
	_ = f.Close()
	if st, err := os.Stat(r.file); err == nil && st.Size() > int64(probeRawCap*8*2) {
		rewriteRawFile(r)
	}
}

func rewriteRawFile(r *rawRing) {
	if r.file == "" {
		return
	}
	var raw []byte
	raw = make([]byte, 0, len(r.samples)*8)
	var buf [8]byte
	for _, s := range r.samples {
		encodeRawSample(buf[:], s)
		raw = append(raw, buf[:]...)
	}
	tmp := r.file + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return
	}
	_ = os.Rename(tmp, r.file)
}

func loadRawFile(path string) []probeSample {
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) < 8 {
		return nil
	}
	cutoff := time.Now().Add(-probeRawRetention).Unix()
	n := len(raw) / 8
	out := make([]probeSample, 0, n)
	for i := 0; i < n; i++ {
		sm := decodeRawSample(raw[i*8 : (i+1)*8])
		if sm.At >= cutoff {
			out = append(out, sm)
		}
	}
	return out
}

func safeNodeFileName(id string) string {
	r := []rune(strings.TrimSpace(id))
	for i, c := range r {
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.'
		if !ok {
			r[i] = '_'
		}
	}
	if len(r) == 0 {
		return "node"
	}
	return string(r)
}

func loadProbeAgg(dir string) {
	raw, err := os.ReadFile(filepath.Join(dir, probeHistoryFile))
	if err != nil {
		return
	}
	var data aggFile
	if json.Unmarshal(raw, &data) != nil || data.Nodes == nil {
		return
	}
	cutoff := time.Now().Add(-probeAggRetention).Unix()
	probeMu.Lock()
	defer probeMu.Unlock()
	for id, list := range data.Nodes {
		out := make([]probeSample, 0, len(list))
		for _, x := range list {
			if x.At >= cutoff {
				out = append(out, x)
			}
		}
		probeAgg[id] = out
	}
}

func saveProbeAggIfDirty() {
	probeMu.Lock()
	if !probeAggDirty {
		probeMu.Unlock()
		return
	}
	probeAggDirty = false
	snapshot := make(map[string][]probeSample, len(probeAgg))
	for k, v := range probeAgg {
		snapshot[k] = append([]probeSample(nil), v...)
	}
	dir := probeEtcDir
	probeMu.Unlock()
	if dir == "" {
		return
	}
	data := aggFile{Nodes: snapshot, UpdatedAt: time.Now().UTC().Format(time.RFC3339)}
	raw, err := json.Marshal(data)
	if err != nil {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	path := filepath.Join(dir, probeHistoryFile)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return
	}
	_ = os.Rename(tmp, path)
}

// reconcileProbeTargets 根据采集开关与当前平台下发节点，增删探针目标并解析 IPv4。
func (s *Server) reconcileProbeTargets() {
	nodes := s.currentNodes()
	addrByID := map[string]string{}
	nameByID := map[string]string{}
	for _, n := range nodes {
		id := nodeKey(n)
		if id == "" {
			continue
		}
		addrByID[id] = nodeAddress(n)
		nameByID[id] = anyString(n["name"])
	}

	enabled := enabledNodeIDs()

	probeMu.Lock()
	defer probeMu.Unlock()
	for id := range probeTargets {
		if !enabled[id] {
			delete(probeTargets, id)
			delete(probeAddrs, id)
		}
	}
	for id := range enabled {
		addr := addrByID[id]
		if addr == "" {
			continue
		}
		t := probeTargets[id]
		if t != nil && probeAddrs[id] == addr {
			t.Name = nameByID[id]
			continue
		}
		ip := resolveIPv4(addr)
		if ip == nil {
			continue
		}
		if t == nil {
			t = &probeTarget{}
			probeTargets[id] = t
		}
		t.ID = id
		t.Name = nameByID[id]
		t.IP = ip
		probeAddrs[id] = addr
	}
}

func resolveIPv4(addr string) net.IP {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return nil
	}
	if ip := net.ParseIP(addr); ip != nil {
		return ip.To4()
	}
	ips, err := net.LookupIP(addr)
	if err != nil {
		return nil
	}
	for _, ip := range ips {
		if v4 := ip.To4(); v4 != nil {
			return v4
		}
	}
	return nil
}

// nodeKey 给节点一个稳定标识：优先 id，其次 name，最后地址。
func nodeKey(n map[string]any) string {
	if v := anyString(n["id"]); v != "" {
		return v
	}
	if v := anyString(n["name"]); v != "" {
		return v
	}
	return nodeAddress(n)
}

func (s *Server) runProbeLoop() {
	sendTicker := time.NewTicker(probeSendEvery)
	snapTicker := time.NewTicker(probeSampleEvery)
	reconTicker := time.NewTicker(5 * time.Second)
	flushTicker := time.NewTicker(30 * time.Second)
	defer sendTicker.Stop()
	defer snapTicker.Stop()
	defer reconTicker.Stop()
	defer flushTicker.Stop()

	s.reconcileProbeTargets()
	for {
		select {
		case <-sendTicker.C:
			s.probeSendTick()
		case <-snapTicker.C:
			s.probeSnapshotTick()
		case <-reconTicker.C:
			s.reconcileProbeTargets()
		case <-flushTicker.C:
			saveProbeAggIfDirty()
		}
	}
}

// --- 历史查询 ---

func parseHistoryRange(r string) (time.Duration, string, bool) {
	switch strings.ToLower(strings.TrimSpace(r)) {
	case "30m":
		return 30 * time.Minute, "30m", true
	case "1h":
		return time.Hour, "1h", true
	case "6h":
		return 6 * time.Hour, "6h", true
	case "12h":
		return 12 * time.Hour, "12h", true
	case "24h":
		return 24 * time.Hour, "24h", true
	}
	return 0, "", false
}

func (s *Server) getConnectivityHistory(c *gin.Context) {
	id := strings.TrimSpace(c.Query("id"))
	if id == "" {
		s.fail(c, 400, "missing id")
		return
	}
	now := time.Now()
	rangeKey := "custom"
	var fromTs, toTs int64
	fromStr := strings.TrimSpace(c.Query("from"))
	toStr := strings.TrimSpace(c.Query("to"))
	if fromStr != "" && toStr != "" {
		f, e1 := strconv.ParseInt(fromStr, 10, 64)
		t, e2 := strconv.ParseInt(toStr, 10, 64)
		if e1 != nil || e2 != nil || t <= f {
			s.fail(c, 400, "invalid from/to")
			return
		}
		fromTs, toTs = f, t
	} else {
		dur, key, ok := parseHistoryRange(c.DefaultQuery("range", "30m"))
		if !ok {
			s.fail(c, 400, "invalid range")
			return
		}
		rangeKey = key
		toTs = now.Unix()
		fromTs = toTs - int64(dur/time.Second)
	}

	// 窗口完全落在原始保留期内才用 1s 原始，否则回退到 1min 聚合。
	rawCutoff := now.Add(-probeRawRetention).Unix()
	useRaw := fromTs >= rawCutoff

	probeMu.Lock()
	var series []probeSample
	if useRaw {
		if r := probeRings[id]; r != nil {
			series = append([]probeSample(nil), r.samples...)
		}
	} else {
		series = append([]probeSample(nil), probeAgg[id]...)
	}
	probeMu.Unlock()

	filtered := make([]probeSample, 0, len(series))
	for _, x := range series {
		if x.At >= fromTs && x.At <= toTs {
			filtered = append(filtered, x)
		}
	}
	points, resSec := downsampleSamples(filtered, probeMaxPoints)

	rows := make([]gin.H, 0, len(points))
	for _, x := range points {
		rows = append(rows, gin.H{
			"at":         time.Unix(x.At, 0).UTC().Format(time.RFC3339),
			"latency_ms": x.LatencyMS,
			"loss_rate":  math.Round(x.LossRate*10) / 10,
			"ok":         x.OK,
		})
	}
	source := "raw_1s"
	if !useRaw {
		source = "agg_1m"
	}
	s.ok(c, gin.H{
		"id":                  id,
		"range":               rangeKey,
		"from":                fromTs,
		"to":                  toTs,
		"resolution_sec":      resSec,
		"retention_hours":     int(probeAggRetention / time.Hour),
		"raw_retention_hours": int(probeRawRetention / time.Hour),
		"source":              source,
		"samples":             rows,
	})
}

// downsampleSamples 将序列按时间桶平均降采样到至多 maxPoints 个点，返回结果与桶宽（秒）。
func downsampleSamples(in []probeSample, maxPoints int) ([]probeSample, int) {
	if len(in) == 0 {
		return in, 0
	}
	if len(in) <= maxPoints {
		res := 0
		if len(in) > 1 {
			res = int(in[len(in)-1].At-in[0].At) / (len(in) - 1)
		}
		return in, res
	}
	span := in[len(in)-1].At - in[0].At
	if span < 1 {
		span = 1
	}
	bucket := int(math.Ceil(float64(span) / float64(maxPoints)))
	if bucket < 1 {
		bucket = 1
	}
	base := in[0].At
	out := make([]probeSample, 0, maxPoints+1)
	var curStart int64 = -1
	var latSum int64
	var latN, n, okN int
	var lossSum float64
	flush := func() {
		if n == 0 {
			return
		}
		lat := 0
		if latN > 0 {
			lat = int(latSum / int64(latN))
		}
		out = append(out, probeSample{At: curStart, LatencyMS: lat, LossRate: lossSum / float64(n), OK: okN > 0})
		latSum, latN, n, okN, lossSum = 0, 0, 0, 0, 0
	}
	for _, s := range in {
		start := base + ((s.At-base)/int64(bucket))*int64(bucket)
		if start != curStart {
			flush()
			curStart = start
		}
		n++
		lossSum += s.LossRate
		if s.OK {
			latN++
			latSum += int64(s.LatencyMS)
			okN++
		}
	}
	flush()
	return out, bucket
}
