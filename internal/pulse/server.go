package pulse

import (
	"net"
	"sync/atomic"
	"time"
)

type record struct {
	version uint64
	ttl     uint32
}

type region struct {
	name string
	conn *net.UDPConn
	done chan struct{}
	live atomic.Pointer[record]
}

func startRegion(name string) (*region, error) {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		return nil, err
	}
	r := &region{name: name, conn: conn, done: make(chan struct{})}
	go r.serve()
	return r, nil
}

func (r *region) serve() {
	defer close(r.done)
	var packet [65535]byte
	for {
		n, peer, err := r.conn.ReadFromUDP(packet[:])
		if err != nil {
			return
		}
		if n > maxPacket {
			continue
		}
		var served record
		if live := r.live.Load(); live != nil {
			served = *live
		}
		if response := txtResponse(packet[:n], served); response != nil {
			_, _ = r.conn.WriteToUDP(response, peer)
		}
	}
}

func (r *region) close() {
	_ = r.conn.Close()
	<-r.done
}

type publication struct {
	current, previous record
	started           time.Time
}

// The demo controller owns the publisher. DNS servers read immutable records.
type publisher struct {
	regions []*region
	latest  publication
	paused  *region
	ttl     uint32
}

func (p *publisher) publish() publication {
	p.latest = publication{
		current:  record{version: p.latest.current.version + 1, ttl: p.ttl},
		previous: p.latest.current,
		started:  time.Now(),
	}
	p.distribute()
	return p.latest
}

func (p *publisher) resume() {
	p.paused = nil
	p.distribute()
}

func (p *publisher) distribute() {
	current := p.latest.current
	for _, r := range p.regions {
		if r != p.paused {
			r.live.Store(&current)
		}
	}
}
