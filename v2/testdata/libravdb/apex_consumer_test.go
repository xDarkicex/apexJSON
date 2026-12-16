package libravdb

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	apexjson "github.com/xDarkicex/apexJSON/v2"
	"github.com/xDarkicex/libravdb/internal/graph"
)

func BenchmarkApexConsumer(b *testing.B) {
	q := cypherMultiPathQuery{kindNames: map[uint8][]string{0: {"knows"}}}
	h := cypherQuantifiedHop{properties: append([]byte{graph.EdgePropertyEncodingVersion}, []byte(`{"since":2019,"role":"editor","active":true,"score":1.25}`)...)}
	m, e := q.relationshipFields(h)
	if e != nil || m["role"] != "editor" || len(m) != 8 {
		b.Fatal(m, e)
	}
	b.Run("RelationshipFields", func(b *testing.B) {
		for b.Loop() {
			if _, err := q.relationshipFields(h); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("JSONMutationRaw", func(b *testing.B) {
		for b.Loop() {
			if _, err := jsonMutationRaw(m); err != nil {
				b.Fatal(err)
			}
		}
	})
	stats := CostModelGraphStats{VertexCount: 5000, EdgeCount: 9000, LabelCounts: map[string]uint64{}, EdgeKindCounts: map[uint16]uint64{}}
	for i := range 64 {
		stats.LabelCounts["label"+strconv.Itoa(i)] = uint64(i + 1)
		stats.EdgeKindCounts[uint16(i)] = uint64(i + 1)
	}
	raw, err := stats.MarshalJSON()
	if err != nil {
		b.Fatal(err)
	}
	var check CostModelGraphStats
	if err = check.UnmarshalJSON(raw); err != nil || check.LabelCounts["label63"] != 64 || check.EdgeKindCounts[10] != 11 {
		b.Fatal(err)
	}
	b.Run("GraphStatsMarshal", func(b *testing.B) {
		for b.Loop() {
			if _, err := stats.MarshalJSON(); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("GraphStatsUnmarshal", func(b *testing.B) {
		for b.Loop() {
			var s CostModelGraphStats
			if err := s.UnmarshalJSON(raw); err != nil {
				b.Fatal(err)
			}
		}
	})
}

// Exercise the SQL ?& path, including parsing and decoder pool checkout.
func BenchmarkApexMembership(b *testing.B) {
	props := make(map[string]int)
	keys := make([]string, 256)
	for i := range keys {
		keys[i] = "prop_" + strconv.Itoa(i+1000)
		props[keys[i]] = i
	}
	raw, err := json.Marshal(props)
	if err != nil {
		b.Fatal(err)
	}
	var doc any = apexjson.RawMessage(raw)
	for _, n := range []int{1, 4, 64} {
		b.Run(strconv.Itoa(n), func(b *testing.B) {
			var query any = keys[len(keys)-n:]
			for b.Loop() {
				ok, err := jsonAnyOrAll(doc, query, true)
				if err != nil || !ok {
					b.Fatal(err)
				}
			}
		})
	}
}

// Time SQL dispatch, JSONB access, the predicate and row materialization.
func BenchmarkApexSQLQuery(b *testing.B) {
	ctx := context.Background()
	db, err := Open(WithStoragePath(":memory:apex_consumer"), WithMetrics(false))
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Query(ctx, "CREATE TABLE docs (id TEXT PRIMARY KEY, payload JSONB)"); err != nil {
		b.Fatal(err)
	}
	keys := make([]string, 256)
	props := make(map[string]int)
	for i := range keys {
		keys[i] = "prop_" + strconv.Itoa(i+1000)
		props[keys[i]] = i
	}
	var rows []string
	for i := range 32 {
		props[keys[0]] = i
		raw, err := json.Marshal(props)
		if err != nil {
			b.Fatal(err)
		}
		rows = append(rows, "('doc"+strconv.Itoa(i)+"','"+string(raw)+"')")
	}
	rows = append(rows, "('miss','{}')")
	if _, err := db.Query(ctx, "INSERT INTO docs (id,payload) VALUES "+strings.Join(rows, ",")); err != nil {
		b.Fatal(err)
	}
	for _, n := range []int{1, 64} {
		query := "SELECT id FROM docs WHERE payload ?& '{" + strings.Join(keys[len(keys)-n:], ",") + "}'"
		b.Run(strconv.Itoa(n), func(b *testing.B) {
			for b.Loop() {
				result, err := db.Query(ctx, query)
				if err != nil {
					b.Fatal(err)
				}
				if result.Total != 32 {
					b.Fatalf("got %d rows", result.Total)
				}
			}
		})
	}
}
