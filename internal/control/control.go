package control

import (
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"runinbg/internal/model"
)

type Handler func(model.ControlRequest) model.ControlResponse

type Server struct {
	listener  net.Listener
	token     string
	handler   Handler
	wg        sync.WaitGroup
	serveDone chan struct{}
	mu        sync.Mutex
	closed    bool
	conns     map[net.Conn]struct{}
}

func Listen(token string, handler Handler) (*Server, error) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("listen for control requests: %w", err)
	}
	s := &Server{
		listener:  listener,
		token:     token,
		handler:   handler,
		conns:     make(map[net.Conn]struct{}),
		serveDone: make(chan struct{}),
	}
	s.wg.Add(1)
	go func() {
		defer close(s.serveDone)
		s.serve()
	}()
	return s, nil
}

func (s *Server) Addr() string {
	return s.listener.Addr().String()
}

func (s *Server) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.mu.Unlock()
	err := s.listener.Close()
	<-s.serveDone
	s.mu.Lock()
	for conn := range s.conns {
		_ = conn.Close()
	}
	s.mu.Unlock()
	s.wg.Wait()
	return err
}

func (s *Server) serve() {
	defer s.wg.Done()
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			s.mu.Lock()
			closed := s.closed
			s.mu.Unlock()
			if closed {
				return
			}
			continue
		}
		s.mu.Lock()
		s.conns[conn] = struct{}{}
		s.mu.Unlock()
		s.wg.Add(1)
		go s.serveConn(conn)
	}
}

func (s *Server) serveConn(conn net.Conn) {
	defer s.wg.Done()
	defer conn.Close()
	defer func() {
		s.mu.Lock()
		delete(s.conns, conn)
		s.mu.Unlock()
	}()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	var req model.ControlRequest
	decoder := json.NewDecoder(io.LimitReader(conn, 64*1024))
	decoder.DisallowUnknownFields()
	response := model.ControlResponse{Message: "invalid request"}
	if err := decoder.Decode(&req); err == nil && req.Version == 1 && constantEqual(req.Token, s.token) {
		response = s.handler(req)
	}
	_ = json.NewEncoder(conn).Encode(response)
}

func Request(address, token, action string, timeout time.Duration) (model.ControlResponse, error) {
	return RequestValue(address, model.ControlRequest{Version: 1, Token: token, Action: action, TimeoutMS: timeout.Milliseconds()}, timeout)
}

func RequestValue(address string, request model.ControlRequest, timeout time.Duration) (model.ControlResponse, error) {
	conn, err := net.DialTimeout("tcp4", address, timeout)
	if err != nil {
		return model.ControlResponse{}, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))
	if request.Version == 0 {
		request.Version = 1
	}
	if err := json.NewEncoder(conn).Encode(request); err != nil {
		return model.ControlResponse{}, err
	}
	var response model.ControlResponse
	if err := json.NewDecoder(conn).Decode(&response); err != nil {
		return model.ControlResponse{}, err
	}
	return response, nil
}

func constantEqual(got, want string) bool {
	return len(got) == len(want) && subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}
