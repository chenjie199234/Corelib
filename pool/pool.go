package pool

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"github.com/chenjie199234/Corelib/container/list"
)

type Pool[T any] struct {
	p           *sync.Pool
	l           *list.List[*node[T]]
	max         uint32
	cur         uint32
	notice      chan struct{}
	timeout     time.Duration
	timeoutfunc func(t T)
	new         func(context.Context) (T, error)
}
type node[T any] struct {
	t    T
	tmer *time.Timer
}

// if max == 0,means no limit
// if timeout <= 0 means no timeout
// timeoutfunc used to tell user which element expired when timeout > 0
// timeoutfunc == nil means don't care about the resource release
// timeoutfunc shouldn't panic inside
// timeout element will be deleted when next Get get it
// new func shouldn't panic inside
// new func shouldn't return T if error is not nil
func NewPool[T any](max uint32, new func(context.Context) (T, error), timeout time.Duration, timeoutfunc func(t T)) *Pool[T] {
	if new == nil {
		panic("missing new func,can't create element in the pool")
	}
	return &Pool[T]{
		p: &sync.Pool{
			New: func() any {
				return &node[T]{}
			},
		},
		l:           list.NewList[*node[T]](),
		max:         max,
		cur:         0,
		notice:      make(chan struct{}, 1),
		timeout:     timeout,
		timeoutfunc: timeoutfunc,
		new: func(ctx context.Context) (t T, e error) {
			//use defer to prevent the panic in new func
			defer func() {
				//this should not happen
				if ee := recover(); ee != nil {
					slog.Error("[pool] new func panic", slog.Any("error", ee))
					e = fmt.Errorf("pool new func panic: %v", ee)
				}
			}()
			t, e = new(ctx)
			return
		},
	}
}

// return: element,putback func(put the element back to the pool),abandon func(this element doesn't need anymore),error
// if error is nil,one of the putback func or abandon func must be called
// if abandon func is called,user should do the clean work(example: the element is a tcp connection,user should close it by self)
func (p *Pool[T]) Get(ctx context.Context) (T, func(), func(), error) {
	for {
		n, e := p.l.Pop(nil)
		if e == nil {
			if p.timeout <= 0 || n.tmer.Stop() {
				//no timeout or not expired
				r := n.t //copy first,then reuse the node struct
				var empty T
				n.t = empty
				n.tmer = nil
				p.p.Put(n)
				if p.max > 0 {
					//putback or abandon 10 times,only wake up one Get(because the notice's buf len is 1)
					//so we need to try to tell other to try Get again
					select {
					case p.notice <- struct{}{}:
					default:
					}
				}
				var once atomic.Bool
				return r, p.putback(r, &once), p.abandon(&once), nil
			}
			//has timeout and already expired
			if p.max > 0 {
				atomic.AddUint32(&p.cur, math.MaxUint32)
			}
			var empty T
			n.t = empty
			n.tmer = nil
			p.p.Put(n)
			continue
		}
		//list is empty
		if p.max == 0 {
			//no limit
			if ctx.Err() != nil {
				var empty T
				return empty, nil, nil, ctx.Err()
			}
			tmp, e := p.new(ctx)
			if e == nil {
				var once atomic.Bool
				return tmp, p.putback(tmp, &once), p.abandon(&once), nil
			}
			var empty T
			return empty, nil, nil, e
		}
		//limit check
		for {
			oldcount := atomic.LoadUint32(&p.cur)
			if oldcount >= p.max {
				//full
				break
			}
			if ctx.Err() != nil {
				//this Get failed because of it's self's problem
				//there maybe other Get wait on the notice,we need to wake up them
				select {
				case p.notice <- struct{}{}:
				default:
				}
				var empty T
				return empty, nil, nil, ctx.Err()
			}
			if !atomic.CompareAndSwapUint32(&p.cur, oldcount, oldcount+1) {
				continue
			}
			//not full,create new element
			tmp, e := p.new(ctx)
			if e != nil {
				//create failed,delete the count
				atomic.AddUint32(&p.cur, math.MaxUint32)
				select {
				case p.notice <- struct{}{}:
				default:
				}
				var empty T
				return empty, nil, nil, e
			}
			//abandon 10 times,only wake up one Get(because the notice's buf len is 1)
			//so we need to try to tell other to try Get again
			select {
			case p.notice <- struct{}{}:
			default:
			}
			var once atomic.Bool
			return tmp, p.putback(tmp, &once), p.abandon(&once), nil
		}
		select {
		case <-ctx.Done():
			var empty T
			return empty, nil, nil, ctx.Err()
		case <-p.notice:
			if e := ctx.Err(); e != nil {
				select {
				case p.notice <- struct{}{}:
				default:
				}
				var empty T
				return empty, nil, nil, e
			}
		}
	}
}
func (p *Pool[T]) putback(t T, once *atomic.Bool) func() {
	return func() {
		if once.Swap(true) {
			return
		}
		n := p.p.Get().(*node[T])
		n.t = t
		n.tmer = nil
		if p.timeout > 0 {
			n.tmer = time.AfterFunc(p.timeout, func() {
				if p.timeoutfunc == nil {
					return
				}
				//use defer to prevent panic in timeout func
				defer func() {
					//this should not happen
					if ee := recover(); ee != nil {
						slog.Error("[pool] timeout func panic", slog.Any("error", ee))
					}
				}()
				p.timeoutfunc(t)
			})
		}
		p.l.Push(n)
		if p.max > 0 {
			select {
			case p.notice <- struct{}{}:
			default:
			}
		}
	}
}
func (p *Pool[T]) abandon(once *atomic.Bool) func() {
	return func() {
		if once.Swap(true) {
			return
		}
		if p.max > 0 {
			atomic.AddUint32(&p.cur, math.MaxUint32)
			select {
			case p.notice <- struct{}{}:
			default:
			}
		}
	}
}
