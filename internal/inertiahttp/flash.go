package inertiahttp

import "maps"

func (s *RenderScope) SetFlash(data map[string]any) {
	s.flash = maps.Clone(data)
}

func (s *RenderScope) AddFlash(data map[string]any) {
	if len(data) == 0 {
		return
	}

	if s.flash == nil {
		s.flash = make(map[string]any, len(data))
	}

	maps.Copy(s.flash, data)
	s.flashChanged = true
}

func (s *RenderScope) FlashData() map[string]any { return s.flash }

func (s *RenderScope) ForgetFlash(keys []string) {
	for _, key := range keys {
		if _, exists := s.flash[key]; exists {
			delete(s.flash, key)
			s.flashChanged = true
		}
	}
}

// PendingFlash reports the flash state to save after the handler responds.
func (s *RenderScope) PendingFlash(pageSent bool) (map[string]any, bool) {
	if pageSent && s.rendered {
		return nil, s.flashChanged || len(s.flash) > 0
	}

	return s.flash, s.flashChanged
}
