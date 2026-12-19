package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"time"

	"github.com/coder/websocket"
)

func main() {
	ctx := context.Background()
	endpoint, err := url.Parse(os.Args[1])
	if err != nil {
		panic(err)
	}
	header := http.Header{"Authorization": {"Bearer " + os.Getenv("CUTOVER_DRILL_TOKEN")}, "Accept-Language": {"en"}}
	if len(os.Args) == 3 {
		conn, _, err := websocket.Dial(ctx, endpoint.String(), &websocket.DialOptions{HTTPHeader: header})
		if err != nil {
			panic(err)
		}
		defer conn.CloseNow()
		conn.SetReadLimit(8 << 20)
		if os.Args[2] != "" {
			if err := conn.Write(ctx, websocket.MessageText, []byte(os.Args[2])); err != nil {
				panic(err)
			}
		}
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				fmt.Printf(`{"close":%d}`+"\n", websocket.CloseStatus(err))
				return
			}
			fmt.Println(string(data))
		}
	}
	var cursor struct {
		Stream string `json:"event_stream"`
		Seq    int64  `json:"event_seq"`
	}
	for {
		query := endpoint.Query()
		if cursor.Stream != "" {
			query.Set("event_stream", cursor.Stream)
			query.Set("event_seq", fmt.Sprint(cursor.Seq))
		}
		endpoint.RawQuery = query.Encode()
		dial, cancel := context.WithTimeout(ctx, 2*time.Second)
		conn, _, err := websocket.Dial(dial, endpoint.String(), &websocket.DialOptions{HTTPHeader: header})
		cancel()
		if err == nil {
			conn.SetReadLimit(8 << 20)
			for {
				_, data, err := conn.Read(ctx)
				if err != nil {
					break
				}
				var event struct {
					Type   string `json:"type"`
					Stream string `json:"event_stream"`
					Seq    *int64 `json:"event_seq"`
				}
				if err := json.Unmarshal(data, &event); err != nil {
					panic(err)
				}
				if event.Stream != "" {
					cursor.Stream = event.Stream
				}
				if event.Seq != nil {
					cursor.Seq = *event.Seq
				}
				switch event.Type {
				case "hello":
					fmt.Println(`{"type":"hello"}`)
				case "hub_update":
					fmt.Println(string(data))
				}
			}
			_ = conn.CloseNow()
		}
		time.Sleep(100 * time.Millisecond)
	}
}
