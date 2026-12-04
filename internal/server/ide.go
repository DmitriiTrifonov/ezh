package server

import (
	"context"
	"fmt"
	"time"

	"github.com/DmitriiTrifonov/ezh/internal/agent"
	"github.com/DmitriiTrifonov/ezh/internal/core"
	"github.com/DmitriiTrifonov/ezh/internal/proto"
	"github.com/DmitriiTrifonov/ezh/internal/rpc"
)

func (s *Session) serveIDE() {
	defer s.ideWg.Done()
	nc, err := Dial(s.opts.Paths, s.opts.Name, time.Second)
	if err != nil {
		s.ideError(err)
		return
	}
	cli := rpc.NewClient(nc)
	defer cli.Close()
	ctx, cancel := context.WithTimeout(s.ctx, 3*time.Second)
	err = cli.Call(ctx, proto.MethodInitialize, proto.InitializeParams{Protocol: proto.Version, Client: "claude-ide"}, nil)
	cancel()
	if err != nil {
		s.ideError(err)
		return
	}
	ide, err := agent.StartIDE(agent.IDEOptions{
		Core: cli, Reviews: s, Dir: s.dir,
		Version: fmt.Sprintf("protocol-%d", proto.Version),
	})
	if err != nil {
		s.ideError(err)
		return
	}
	s.idePort.Store(int64(ide.Port()))
	<-s.ctx.Done()
	_ = ide.Close()
}

func (s *Session) ideError(err error) {
	s.run(func(c *core.Core) { c.Warn("Claude IDE: " + err.Error()) })
}

func (s *Session) agentEnvironment() []string {
	port := s.idePort.Load()
	if port == 0 {
		return nil
	}
	return []string{
		"ENABLE_IDE_INTEGRATION=true",
		fmt.Sprintf("CLAUDE_CODE_SSE_PORT=%d", port),
	}
}
