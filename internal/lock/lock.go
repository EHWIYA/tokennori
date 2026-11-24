// 패키지 lock은 수집 작업의 중복 실행을 막는다.
package lock

import (
	"errors"
	"os"
	"syscall"
)

var ErrLocked = errors.New("다른 수집이 실행 중")

type Lock struct{ f *os.File }

func Acquire(path string) (*Lock, error) {
	f, e := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return nil, e
	}
	if e = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
		f.Close()
		if errors.Is(e, syscall.EWOULDBLOCK) || errors.Is(e, syscall.EAGAIN) {
			return nil, ErrLocked
		}
		return nil, e
	}
	return &Lock{f}, nil
}
func (l *Lock) Close() error {
	e := syscall.Flock(int(l.f.Fd()), syscall.LOCK_UN)
	c := l.f.Close()
	if e != nil {
		return e
	}
	return c
}
