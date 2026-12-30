/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

	http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/
package portal

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"k8s.io/apimachinery/pkg/watch"
	"sigs.k8s.io/controller-runtime/pkg/client"

	runwayv1alpha1 "github.com/pranjalbareth/runway/api/v1alpha1"
)

// newEntry is one line of a log, sent the moment it is written.
type newEntry struct {
	Record      string                  `json:"record"`
	Environment string                  `json:"environment"`
	Entry       runwayv1alpha1.LogEntry `json:"entry"`
}

// changed tells the page that something is different, so it reads it again.
type changed struct {
	Kind string `json:"kind"`
	Name string `json:"name,omitempty"`
}

// stream writes Server-Sent Events.
type stream struct {
	w   http.ResponseWriter
	out *http.ResponseController
	// seen is the last entry sent of each record.
	seen map[string]int64
}

func (s *stream) comment(text string) {
	_, _ = fmt.Fprintf(s.w, ": %s\n\n", text)
	_ = s.out.Flush()
}

func (s *stream) send(event string, data any) {
	body, _ := json.Marshal(data)
	_, _ = fmt.Fprintf(s.w, "event: %s\ndata: %s\n\n", event, body)
	_ = s.out.Flush()
}

// events is the one stream a browser keeps open. It carries log entries as
// they are written, and for everything else only the fact that it changed:
// the page then reads it again, so it never holds a state of its own.
//
// If the API server ends a watch (it does so routinely, and with 410 Gone when
// the resource version is too old), all of them start again and a "resync"
// event covers anything missed in between.
func (s *Server) events(c call) error {
	h := c.w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	out := &stream{w: c.w, out: http.NewResponseController(c.w)}
	out.comment("connected")

	tick := time.NewTicker(keepAlive)
	defer tick.Stop()
	for c.r.Context().Err() == nil {
		if err := s.follow(c, out, tick.C); err != nil {
			s.Log.V(1).Info("Watch failed; retrying", "error", err.Error())
		}
		select {
		case <-c.r.Context().Done():
		case <-time.After(rewatchPause):
		}
	}
	return nil
}

// follow passes on changes until one of the watches ends.
func (s *Server) follow(c call, out *stream, tick <-chan time.Time) error {
	ctx, cancel := context.WithCancel(c.r.Context())
	defer cancel()

	// Entries that exist now are not news. The page reads them after "resync".
	var records runwayv1alpha1.EnvironmentRecordList
	if err := c.kube.List(ctx, &records); err != nil {
		return err
	}
	out.seen = map[string]int64{}
	for _, r := range records.Items {
		out.seen[r.Name] = r.Spec.LastID
	}
	var watches [4]<-chan watch.Event
	for i, list := range []client.ObjectList{
		&runwayv1alpha1.EnvironmentRecordList{}, &runwayv1alpha1.EnvironmentList{},
		&runwayv1alpha1.ConnectionsList{}, &runwayv1alpha1.EnvironmentTemplateList{},
	} {
		w, err := c.kube.Watch(ctx, list)
		if err != nil {
			return err
		}
		defer w.Stop()
		watches[i] = w.ResultChan()
	}
	out.send("resync", changed{})

	for {
		var ev watch.Event
		var open bool
		select {
		case <-ctx.Done():
			return nil
		case <-tick:
			out.comment("keepalive")
			continue
		case ev, open = <-watches[0]:
		case ev, open = <-watches[1]:
		case ev, open = <-watches[2]:
		case ev, open = <-watches[3]:
		}
		if !open || ev.Type == watch.Error {
			return nil
		}
		out.pass(ev)
	}
}

func (s *stream) pass(ev watch.Event) {
	switch obj := ev.Object.(type) {
	case *runwayv1alpha1.EnvironmentRecord:
		for _, e := range obj.Spec.Entries {
			if ev.Type != watch.Deleted && e.ID > s.seen[obj.Name] {
				s.send("entry", newEntry{Record: obj.Name, Environment: obj.Spec.Environment, Entry: e})
			}
		}
		if s.seen[obj.Name] != obj.Spec.LastID || ev.Type == watch.Deleted {
			s.seen[obj.Name] = obj.Spec.LastID
			s.send("change", changed{Kind: "record", Name: obj.Name})
		}
	case *runwayv1alpha1.Environment:
		s.send("change", changed{Kind: "environment", Name: obj.Name})
	case *runwayv1alpha1.Connections:
		s.send("change", changed{Kind: "connections"})
	case *runwayv1alpha1.EnvironmentTemplate:
		s.send("change", changed{Kind: "template", Name: obj.Name})
	}
}
