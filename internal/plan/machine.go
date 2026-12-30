// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package plan

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/zclconf/go-cty/cty"

	"github.com/opentofa/opentofa/internal/agent"
	"github.com/opentofa/opentofa/internal/config"
	"github.com/opentofa/opentofa/internal/logging"
	"github.com/opentofa/opentofa/internal/resource"
	"github.com/opentofa/opentofa/internal/state"
	"github.com/opentofa/opentofa/internal/transport"
)

// Connect returns the machine of a host.
type Connect func(transport.Host) (transport.Machine, error)

// maxParallel is the number of machines that are connected to, or changed, at
// the same time, unless there is a limit.
const maxParallel = 10

// maxWaiting is the number of connections that wait for an answer at the same time. One
// that has none after answerDelay no longer counts among those above: machines that are
// off would otherwise take the place of the others, one timeout after the other.
const maxWaiting = 64

// answerDelay is a variable for the tests.
var answerDelay = 2 * time.Second

// machines holds a connection to each machine that was needed. Several
// goroutines can use it.
type machines struct {
	connect Connect
	slots   chan struct{}
	// waiting has room for the connections that are being opened, answered or not.
	waiting chan struct{}
	// limited tells that a request takes a slot too.
	limited bool
	// patience is how long to wait for a machine that undoes a change.
	patience time.Duration
	// starting is how long each machine may take to answer the first time, by endpoint.
	starting map[string]time.Duration
	// interrupted ends the wait, nil when nothing does.
	interrupted <-chan struct{}

	mutex sync.Mutex
	open  map[string]*connection
	// aside knows the machines that cannot be reached, nil when they are errors.
	aside *asides
	// trust knows the keys of the systems that tofa made.
	trust *trust
}

func newMachines(connect Connect) *machines {
	return &machines{connect: connect, slots: make(chan struct{}, maxParallel), waiting: make(chan struct{}, maxWaiting), patience: 30 * time.Second, open: map[string]*connection{}, trust: &trust{machines: map[string]*succession{}}}
}

// limit applies the limit of the group of an engine, which may be nil.
func (m *machines) limit(engine *Engine) *machines {
	if engine != nil {
		m.aside, m.trust = &engine.aside, &engine.trust
		m.interrupted = engine.group.Interrupted()
		m.slots, m.waiting, m.limited = engine.group.requests, engine.group.waiting, engine.group.limited
	}
	return m
}

// connection is a machine that answers one request at a time.
type connection struct {
	// name is the one of the machine in the logs.
	name string
	host transport.Host
	// aside gets the machine once it is lost.
	aside *asides
	lost  bool
	// keys are the ones that the machine was expected to have.
	keys string
	// awaits is the system that the machine is to run before anything else is done there, and
	// installed tells that this command made it.
	awaits    atomic.Pointer[awaited]
	installed atomic.Bool
	// slots has room for the requests of all the machines, nil without a limit.
	slots   chan struct{}
	once    sync.Once
	mutex   sync.Mutex
	machine transport.Machine
	err     error
}

func (c *connection) Do(request agent.Request) (*resource.Object, error) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	if c.slots != nil {
		// The machine is free: a slot is only held while it answers.
		c.slots <- struct{}{}
		defer func() { <-c.slots }()
	}
	object, err := send(c.name, c.machine, request)
	var unreachable *transport.Unreachable
	if errors.As(err, &unreachable) {
		c.lost = true
		c.aside.note(c.host, err)
	}
	return object, err
}

// send sends a request to a machine. Its logs have neither the object nor the message
// of an error, which can hold what the machine has.
func send(name string, machine transport.Machine, request agent.Request) (*resource.Object, error) {
	start := time.Now()
	about := []any{"machine", name, "operation", string(request.Operation), "type", request.Type, "key", request.Key, "privileged", request.Privileged}
	logging.Trace("sending a request to an agent", about...)
	object, err := machine.Do(request)
	logging.Debug("agent answered", append(about, "found", object != nil, "failed", err != nil, logging.Since(start))...)
	return object, err
}

// get returns the connection to a machine. It connects the first time only,
// also when that fails.
func (m *machines) get(host transport.Host) (*connection, error) {
	if reason, away := m.aside.reason(host); away {
		return nil, fmt.Errorf("cannot reach %s: %s", host.Address, reason)
	}
	m.mutex.Lock()
	c, ok := m.open[host.Endpoint()]
	if !ok {
		c = &connection{name: host.Name(), host: host, aside: m.aside, keys: host.Keys}
		if m.limited {
			c.slots = m.slots
		}
		m.open[host.Endpoint()] = c
	}
	m.mutex.Unlock()
	if c.keys != host.Keys {
		return nil, fmt.Errorf("several hosts have the address %s and not the same host_key: give them the same one", host.Address)
	}

	c.once.Do(func() {
		if c.machine, c.err = m.start(host); c.err != nil {
			m.aside.note(host, c.err)
			c.err = fmt.Errorf("cannot reach %s: %w", host.Address, c.err)
		}
	})
	if c.err != nil {
		return nil, c.err
	}
	return c, nil
}

// expect tells how long a machine may take to answer, when it is reached for the first time.
func (m *machines) expect(host transport.Host, patience time.Duration) {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	if m.starting == nil {
		m.starting = map[string]time.Duration{}
	}
	m.starting[host.Endpoint()] = patience
}

// isOpen tells whether a machine was already reached, or tried.
func (m *machines) isOpen(host transport.Host) bool {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	return m.open[host.Endpoint()] != nil
}

// start opens the connection to a machine, which may still be starting. Only the absence of
// an answer is waited for: another key, or a user that is refused, is an error at once.
func (m *machines) start(host transport.Host) (transport.Machine, error) {
	m.mutex.Lock()
	patience := m.starting[host.Endpoint()]
	m.mutex.Unlock()
	deadline := time.Now().Add(patience)
	for {
		release := m.take()
		machine, err := m.dial(host)
		release()
		var unreachable *transport.Unreachable
		if patience == 0 || !errors.As(err, &unreachable) {
			return machine, err
		}
		if !time.Now().Before(deadline) {
			return nil, &transport.Unreachable{Err: fmt.Errorf("it does not answer after %d seconds: %w. Look at its console, then apply again. start_timeout gives it more time", int(patience.Seconds()), err)}
		}
		select {
		case <-m.interrupted:
			return nil, errors.New("interrupted while the machine starts: apply again to go on")
		case <-time.After(restartPause):
		}
	}
}

// take waits for the turn of a connection to open, and returns what ends it.
func (m *machines) take() (release func()) {
	m.waiting <- struct{}{}
	m.slots <- struct{}{}
	leave := sync.OnceFunc(func() { <-m.slots })
	timer := time.AfterFunc(answerDelay, leave)
	return func() {
		timer.Stop()
		leave()
		<-m.waiting
	}
}

// close ends the connections. Nothing else uses them any more.
func (m *machines) close() error {
	var open []*connection
	for _, c := range m.open {
		if c.err == nil {
			open = append(open, c)
		}
	}
	clear(m.open)
	errs := make([]error, len(open))
	each(len(open), func(i int) {
		// One that was lost has nothing more to tell.
		if err := open[i].machine.Close(); !open[i].lost {
			errs[i] = err
		}
	})
	return errors.Join(errs...)
}

// each calls a function with every number below n, all at the same time, and
// waits for the end of the calls.
func each(n int, call func(i int)) {
	var group sync.WaitGroup
	for i := range n {
		group.Go(func() { call(i) })
	}
	group.Wait()
}

// recorded returns what the state keeps of a place, on a host.
func (p place) recorded(hostName string) *state.Resource {
	recorded := &state.Resource{
		Type:       p.typeName,
		Host:       hostName,
		Connection: config.ConnectionSSH,
		Address:    p.host.Address,
		User:       p.host.User,
		Port:       p.host.Port,
		Privileged: p.privileged,
	}
	if p.host.Keys != "" {
		recorded.HostKey = strings.Fields(p.host.Keys)
	}
	if p.host.Local {
		recorded.Connection = config.ConnectionLocal
	}
	return recorded
}

// place is where the objects of a type are read and written.
type place struct {
	host       transport.Host
	machine    *connection
	typeName   string
	privileged bool
	// files are the paths of the managed files of the machine.
	files map[string]bool
	// matches is what is ignored in the texts of the object, nil for nothing.
	matches *resource.Matches
	// wanted and known are what a type that recognises its objects needs to read one: the
	// declared object, and what the state has of it.
	wanted *resource.Object
	known  map[string]string
	// needed is what the state has of the object that this one needs.
	needed map[string]string
	// early tells that the object is managed before the machine runs its system.
	early bool
}

// read returns an object, with those of the ones it brought that are still
// there.
func (p place) read(key string, brought map[string]string) (*resource.Object, error) {
	if p.awaits() != nil {
		// The system that will run has nothing of it yet.
		return nil, nil
	}
	object, err := p.do(agent.Request{Operation: agent.Read, Key: key, Brought: slices.Sorted(maps.Keys(brought)), Erased: p.matches.OfContent(), Object: p.wanted, Known: p.allKnown()})
	if object != nil {
		object.Content = p.own(object.Content)
	}
	return object, err
}

// own returns the content of an object without what other resources manage: a
// file that is managed on its own is not a change of its package.
func (p place) own(content []byte) []byte {
	if p.typeName != "package" || content == nil {
		return content
	}
	return resource.WithoutFiles(content, p.files)
}

// write creates or changes an object, and returns what came with it. What recognises
// the object is kept for the next reading.
func (p *place) write(object *resource.Object) (brought map[string]string, err error) {
	result, err := p.do(agent.Request{Operation: agent.Write, Object: object, Known: p.needed})
	if result == nil {
		return nil, err
	}
	if result.Attributes != nil {
		p.known = result.Attributes
	}
	return result.Brought, err
}

func (p place) remove(key string, options map[string]string) error {
	_, err := p.do(agent.Request{Operation: agent.Delete, Key: key, Options: options})
	return err
}

// prune removes what nothing needs any more, as the options of what brought it
// tell, and returns what is left.
func (p place) prune(names []string, options map[string]string) (left map[string]string, err error) {
	result, err := p.do(agent.Request{Operation: agent.Prune, Brought: names, Options: options})
	if result == nil {
		return nil, err
	}
	return result.Brought, err
}

func (p place) do(request agent.Request) (*resource.Object, error) {
	if system := p.awaits(); system != nil {
		return nil, fmt.Errorf("the machine does not run %s yet: nothing is done on the system that installs it", system.address)
	}
	request.Type = p.typeName
	request.Privileged = p.privileged
	object, err := p.machine.Do(request)
	if err != nil && !p.privileged && (strings.Contains(err.Error(), "permission denied") || strings.Contains(err.Error(), "operation not permitted")) {
		return nil, fmt.Errorf("%w (privileged = true manages it as root)", err)
	}
	return object, err
}

// reach tells how to reach a declared host. It is false when a value is not
// known, or when there is no host as its key is not. It is false too as long as the host
// waits for something else.
func reach(declared *config.Host) (transport.Host, bool) {
	if declared == nil || declared.Waits {
		return transport.Host{}, false
	}
	connection := declared.Value.GetAttr("connection")
	if !connection.IsKnown() || connection.Type() != cty.String {
		return transport.Host{}, false
	}
	if connection.AsString() == config.ConnectionLocal {
		return transport.Host{Local: true}, true
	}
	address, user, port, keys := declared.Value.GetAttr("address"), declared.Value.GetAttr("user"), declared.Value.GetAttr("port"), declared.Value.GetAttr("host_key")
	if !address.IsKnown() || !user.IsKnown() || !port.IsKnown() || !keys.IsWhollyKnown() || address.IsNull() {
		return transport.Host{}, false
	}
	host := transport.Host{Address: address.AsString()}
	if !user.IsNull() {
		host.User = user.AsString()
	}
	if !port.IsNull() {
		number, _ := port.AsBigFloat().Int64()
		host.Port = int(number)
	}
	if !keys.IsNull() {
		var expected []string
		for _, one := range keys.AsValueSlice() {
			expected = append(expected, one.AsString())
		}
		slices.Sort(expected)
		host.Keys = transport.JoinKeys(slices.Compact(expected))
	}
	return host, true
}

// lastHost tells how to reach the host of a resource of the state. The
// declaration of the host comes first, as the address of a machine can change;
// a host that is no longer declared is reached as it was, unless another one has its
// address, which then tells the keys to expect.
func lastHost(configuration *config.Config, recorded *state.Resource) transport.Host {
	local := recorded.Connection == config.ConnectionLocal
	host := transport.Host{Local: local, Address: recorded.Address, User: recorded.User, Port: recorded.Port, Keys: transport.JoinKeys(recorded.HostKey)}
	if declared, ok := configuration.Hosts[recorded.Host]; ok {
		if current, known := reach(declared); known && current.Local == local {
			return current
		}
	}
	for _, name := range slices.Sorted(maps.Keys(configuration.Hosts)) {
		if current, known := reach(configuration.Hosts[name]); known && current.Endpoint() == host.Endpoint() {
			host.Keys = current.Keys
			break
		}
	}
	return host
}

// lastPlace returns where a resource of the state is.
func (p *Plan) lastPlace(configuration *config.Config, recorded *state.Resource) (place, error) {
	last, err := p.place(lastHost(configuration, recorded), recorded.Type, recorded.Privileged)
	if kind, ok := resource.Lookup(recorded.Type); ok && err == nil {
		last.matches, err = resource.Match(kind, recorded.Matches)
		last.recognise(kind, nil, recorded)
		last.needed = p.neededBy(configuration, last.host, kind, recorded.Attributes)
	}
	return last, err
}

func (p *Plan) place(host transport.Host, typeName string, privileged bool) (place, error) {
	machine, err := p.machines.get(host)
	return place{host: host, machine: machine, typeName: typeName, privileged: privileged, files: p.files[host.Endpoint()]}, err
}

// managedFiles returns the paths of the files that are managed on each
// machine, or were until now.
func managedFiles(configuration *config.Config, declared []target, recorded *state.State) map[string]map[string]bool {
	files := map[string]map[string]bool{}
	add := func(host transport.Host, typeName, path string) {
		if typeName != "file" && typeName != "symlink" {
			return
		}
		if files[host.Endpoint()] == nil {
			files[host.Endpoint()] = map[string]bool{}
		}
		files[host.Endpoint()][path] = true
	}
	for _, t := range declared {
		if t.reachable && t.key != "" {
			add(t.host, t.declared.Type, t.key)
		}
	}
	for _, r := range recorded.Resources {
		add(lastHost(configuration, r), r.Type, r.Attributes["path"])
	}
	return files
}
