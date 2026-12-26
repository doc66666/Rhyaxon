package rhyax

import "errors"

// Read the selection independently from the engine lock. Model requests
// never hold either lock while waiting for the provider.
func (e *Engine) currentModel() Model {
	e.modelMu.RLock()
	defer e.modelMu.RUnlock()
	return e.model
}

// SwitchModel is an idle-only transaction. No in-flight assignment can
// silently cross provider boundaries. The persisted state has no credentials.
func (e *Engine) SwitchModel(m Model, persist func() error) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if m == nil || e.stopped || len(e.running) != 0 || e.planSlots != 0 {
		return errors.New("本机有任务正在执行，空闲后再更换模型")
	}
	old := e.model
	set := func(model Model) {
		e.modelMu.Lock()
		e.model = model
		e.modelMu.Unlock()
	}
	s := &e.state
	beforeModel, beforeWorker, beforeProvider, beforeEffort := s.Model, s.WorkerModel, s.Provider, s.Effort
	s.Model, s.WorkerModel, s.Provider, s.Effort = m.Name(), m.Name(), "OpenAI 兼容", ""
	if v, ok := m.(*ChatModel); ok {
		s.WorkerModel = v.worker
		if v.deep {
			s.Provider = "DeepSeek"
			s.Effort = v.effort
		}
		if v.responses {
			s.Provider = "Responses"
			s.Effort = v.effort
		}
	}
	set(m)
	if err := e.commit(); err != nil {
		set(old)
		e.rollback()
		return errors.New("未能保存运行状态，已保留原模型")
	}
	if persist != nil {
		if err := persist(); err != nil {
			set(old)
			// The provider itself is never read from the state snapshot.
			s.Model, s.WorkerModel, s.Provider, s.Effort = beforeModel, beforeWorker, beforeProvider, beforeEffort
			if e.commit() != nil {
				return errors.New("本机存储出错，模型切换已取消，请检查磁盘空间")
			}
			return errors.New("系统未能更新密钥存储，已保留原配置")
		}
	}
	return nil
}
