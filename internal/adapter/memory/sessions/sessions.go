package sessions

import (
	"sync"

	domainauth "epsgen/internal/domain/auth"
)

type Store struct {
	mu    sync.Mutex
	items map[string]domainauth.Session
}

func New() *Store {
	return &Store{items: map[string]domainauth.Session{}}
}

func (s *Store) Save(session domainauth.Session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.items[session.Token] = session
}

func (s *Store) Get(token string) (domainauth.Session, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	session, ok := s.items[token]
	return session, ok
}

func (s *Store) Delete(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.items, token)
}

func (s *Store) DeleteUser(userID int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for token, session := range s.items {
		if session.Account.ID == userID {
			delete(s.items, token)
		}
	}
}

func (s *Store) Refresh(token string, account domainauth.Account) {
	s.mu.Lock()
	defer s.mu.Unlock()
	session, ok := s.items[token]
	if !ok {
		return
	}
	session.Account = account
	s.items[token] = session
}
