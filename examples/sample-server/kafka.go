// A small imitation of Kafka behind the Confluent REST Proxy: publish to a topic, then read it
// back as a consumer in a group or as a stream. One partition per topic, everything in memory,
// and a consumer always continues from where its group left off.
package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"sync"
	"time"
)

const maxRecords = 1000 // per topic

type record struct {
	Topic     string          `json:"topic"`
	Key       json.RawMessage `json:"key"`
	Value     json.RawMessage `json:"value"`
	Partition int             `json:"partition"`
	Offset    int             `json:"offset"`
}

type broker struct {
	mu        sync.Mutex
	topics    map[string][]record
	consumers map[string][]string // "group/instance" -> subscribed topics
	offsets   map[string]int      // "group/topic" -> next offset to read
}

// poll returns what the consumer has not read yet and marks it read.
func (b *broker) poll(group, id string) (out []record, ok bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	topics, ok := b.consumers[group+"/"+id]
	if !ok {
		return nil, false
	}
	out = []record{}
	for _, topic := range topics {
		at := group + "/" + topic
		if records := b.topics[topic]; b.offsets[at] < len(records) {
			out = append(out, records[b.offsets[at]:]...)
			b.offsets[at] = len(records)
		}
	}
	return out, true
}

func (b *broker) from(topic string, offset int) []record {
	b.mu.Lock()
	defer b.mu.Unlock()
	records := b.topics[topic]
	return slices.Clone(records[min(offset, len(records)):])
}

func registerKafka(mux *http.ServeMux) {
	b := &broker{topics: map[string][]record{}, consumers: map[string][]string{}, offsets: map[string]int{}}
	decode := func(w http.ResponseWriter, r *http.Request, into any) bool {
		err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(into)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON")
		}
		return err == nil
	}
	noConsumer := func(w http.ResponseWriter) {
		writeError(w, http.StatusNotFound, "consumer instance not found; create it first")
	}

	mux.HandleFunc("GET /kafka/topics", func(w http.ResponseWriter, _ *http.Request) {
		b.mu.Lock()
		defer b.mu.Unlock()
		names := slices.Sorted(maps.Keys(b.topics))
		if names == nil {
			names = []string{}
		}
		writeJSON(w, http.StatusOK, names)
	})
	mux.HandleFunc("GET /kafka/topics/{topic}", func(w http.ResponseWriter, r *http.Request) {
		b.mu.Lock()
		defer b.mu.Unlock()
		records, ok := b.topics[r.PathValue("topic")]
		if !ok {
			writeError(w, http.StatusNotFound, "topic not found")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"name": r.PathValue("topic"),
			"partitions": []map[string]int{{"partition": 0, "records": len(records)}}})
	})

	// publishing creates the topic
	mux.HandleFunc("POST /kafka/topics/{topic}", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Records []struct{ Key, Value json.RawMessage }
		}
		if !decode(w, r, &in) {
			return
		}
		topic := r.PathValue("topic")
		b.mu.Lock()
		defer b.mu.Unlock()
		if len(in.Records) == 0 || len(b.topics[topic])+len(in.Records) > maxRecords {
			writeError(w, http.StatusUnprocessableEntity, fmt.Sprintf("records must hold 1 or more, and a topic at most %d", maxRecords))
			return
		}
		offsets := []map[string]int{}
		for _, m := range in.Records {
			offset := len(b.topics[topic])
			b.topics[topic] = append(b.topics[topic], record{Topic: topic, Key: m.Key, Value: m.Value, Offset: offset})
			offsets = append(offsets, map[string]int{"partition": 0, "offset": offset})
		}
		writeJSON(w, http.StatusOK, map[string]any{"offsets": offsets})
	})

	mux.HandleFunc("POST /kafka/consumers/{group}", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Name string }
		if !decode(w, r, &in) {
			return
		}
		if in.Name == "" {
			in.Name = newSecret()
		}
		group := r.PathValue("group")
		b.mu.Lock()
		defer b.mu.Unlock()
		b.consumers[group+"/"+in.Name] = []string{}
		writeJSON(w, http.StatusOK, map[string]string{"instance_id": in.Name,
			"base_uri": "http://" + r.Host + "/kafka/consumers/" + group + "/instances/" + in.Name})
	})

	const instance = "/kafka/consumers/{group}/instances/{id}"
	key := func(r *http.Request) string { return r.PathValue("group") + "/" + r.PathValue("id") }
	mux.HandleFunc("POST "+instance+"/subscription", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Topics []string }
		if !decode(w, r, &in) {
			return
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		if _, ok := b.consumers[key(r)]; !ok {
			noConsumer(w)
			return
		}
		b.consumers[key(r)] = in.Topics
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET "+instance+"/subscription", func(w http.ResponseWriter, r *http.Request) {
		b.mu.Lock()
		defer b.mu.Unlock()
		topics, ok := b.consumers[key(r)]
		if !ok {
			noConsumer(w)
			return
		}
		writeJSON(w, http.StatusOK, map[string][]string{"topics": topics})
	})
	mux.HandleFunc("GET "+instance+"/records", func(w http.ResponseWriter, r *http.Request) {
		records, ok := b.poll(r.PathValue("group"), r.PathValue("id"))
		if !ok {
			noConsumer(w)
			return
		}
		writeJSON(w, http.StatusOK, records)
	})
	mux.HandleFunc("DELETE "+instance, func(w http.ResponseWriter, r *http.Request) {
		b.mu.Lock()
		defer b.mu.Unlock()
		if _, ok := b.consumers[key(r)]; !ok {
			noConsumer(w)
			return
		}
		delete(b.consumers, key(r))
		w.WriteHeader(http.StatusNoContent)
	})

	// Subscribing as server-sent events: what the topic holds, then whatever arrives within ?wait.
	mux.HandleFunc("GET /kafka/topics/{topic}/stream", func(w http.ResponseWriter, r *http.Request) {
		wait, err := time.ParseDuration(r.URL.Query().Get("wait"))
		if err != nil || wait < 0 || wait > time.Minute {
			wait = 3 * time.Second
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		rc := http.NewResponseController(w)
		rc.Flush()
		end, offset := time.After(wait), 0
		for {
			for _, rec := range b.from(r.PathValue("topic"), offset) {
				data, _ := json.Marshal(rec)
				fmt.Fprintf(w, "id: %d\ndata: %s\n\n", rec.Offset, data)
				offset = rec.Offset + 1
			}
			if rc.Flush() != nil {
				return
			}
			select {
			case <-end:
				return
			case <-r.Context().Done():
				return
			case <-time.After(50 * time.Millisecond):
			}
		}
	})
}
