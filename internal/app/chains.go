package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"local/loop/internal/profile"
	"local/loop/internal/proxy"
)

// SaveChain persists a two-hop chain rule, validates it with sing-box, and
// applies it live if the proxy is currently running, rolling back on failure.
func (s *Service) SaveChain(ctx context.Context, backend proxy.Backend, chain profile.ProxyChain, running bool) (bool, error) {
	if s.Remote != nil {
		result, err := s.Remote.Execute(ctx, Operation{Action: "save_chain", Chain: &chain})
		return result.Running, err
	}
	if s.ConfigPath != "" {
		return running, errors.New("完整配置模式不支持链式代理")
	}
	if err := ctx.Err(); err != nil {
		return running, err
	}
	if s.coreErr != nil {
		return running, s.coreErr
	}
	previous, existed, err := s.Store.ReadChainsRaw()
	if err != nil {
		return running, err
	}
	saved, err := s.Store.SaveChain(chain)
	if err != nil {
		return running, err
	}
	rollback := func() error { return s.Store.RestoreChains(previous, existed) }
	pairConfig, err := s.Store.CompileChainPair(saved.Relay, saved.Exit)
	if err != nil {
		return running, errors.Join(err, rollback())
	}
	checkCtx, checkCancel := context.WithTimeout(ctx, 20*time.Second)
	err = proxy.CheckConfiguration(checkCtx, s.CorePath, pairConfig)
	checkCancel()
	if err != nil {
		return running, errors.Join(err, rollback())
	}
	return s.applyChainChange(ctx, backend, running, rollback)
}

// DeleteChain removes a chain rule and applies the change live if running.
func (s *Service) DeleteChain(ctx context.Context, backend proxy.Backend, id string, running bool) (bool, error) {
	if s.Remote != nil {
		result, err := s.Remote.Execute(ctx, Operation{Action: "delete_chain", ID: id})
		return result.Running, err
	}
	if s.ConfigPath != "" {
		return running, errors.New("完整配置模式不支持链式代理")
	}
	if err := ctx.Err(); err != nil {
		return running, err
	}
	previous, existed, err := s.Store.ReadChainsRaw()
	if err != nil {
		return running, err
	}
	if err := s.Store.DeleteChain(id); err != nil {
		return running, err
	}
	rollback := func() error { return s.Store.RestoreChains(previous, existed) }
	return s.applyChainChange(ctx, backend, running, rollback)
}

func (s *Service) applyChainChange(ctx context.Context, backend proxy.Backend, running bool, rollback func() error) (bool, error) {
	if !running {
		return false, nil
	}
	if mode, err := s.Store.Mode(); err == nil && mode == profile.ModeDirect {
		ports, portsErr := s.Store.ProxyPorts()
		if portsErr != nil {
			return true, errors.Join(portsErr, rollback())
		}
		if !ports.GlobalEnabled {
			return true, nil
		}
	}
	if s.coreErr != nil {
		return true, errors.Join(s.coreErr, rollback())
	}
	config, err := s.Store.Compile()
	if err == nil {
		checkCtx, checkCancel := context.WithTimeout(ctx, 20*time.Second)
		err = proxy.CheckConfiguration(checkCtx, s.CorePath, config)
		checkCancel()
	}
	if err != nil {
		return true, errors.Join(err, rollback())
	}
	if err := ctx.Err(); err != nil {
		return true, errors.Join(err, rollback())
	}
	start := func() error {
		startCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		return backend.Start(startCtx)
	}
	if err := backend.Stop(); err != nil {
		return false, errors.Join(fmt.Errorf("停止旧连接失败，未应用链式代理修改，请重试连接：%w", err), rollback())
	}
	if err := start(); err != nil {
		cleanupErr := backend.Stop()
		restoreErr := rollback()
		if cleanupErr != nil || restoreErr != nil || ctx.Err() != nil {
			return false, errors.Join(fmt.Errorf("链式代理应用失败：%w", err), cleanupErr, restoreErr, ctx.Err())
		}
		if restartErr := start(); restartErr != nil {
			return false, errors.Join(fmt.Errorf("链式代理应用失败，已恢复原配置：%w", err), fmt.Errorf("原连接恢复失败，请重试连接：%w", restartErr), backend.Stop())
		}
		return true, fmt.Errorf("链式代理应用失败，已恢复原配置并重新连接：%w", err)
	}
	return true, nil
}
