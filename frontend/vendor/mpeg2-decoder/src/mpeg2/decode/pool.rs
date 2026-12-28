//! Sharing the work on a picture with other threads.
//!
//! The decoder starts no threads: WebAssembly cannot. Whoever runs it lends it
//! some by calling [`help_decoding`] on them. Without any, or before they have
//! started, the thread that decodes does all the work, on the same path.

// The one place that needs `unsafe`: a thread that was there before the
// picture is handed a task that borrows it, which no lifetime can express.
#![allow(unsafe_code)]

use std::sync::atomic::{AtomicU32, Ordering};
use std::sync::{Condvar, Mutex, MutexGuard, PoisonError, TryLockError};
use std::time::Duration;

/// Work that any number of threads can do together, each by calling it once.
type Task<'a> = dyn Fn() + Sync + 'a;

static POOL: Pool = Pool::new();

/// Do `task` on this thread and on all that help, and return when every one
/// of them has finished with it.
pub(crate) fn run(task: &Task<'_>) {
    POOL.run(task);
}

/// Lend this thread to every decoder of the program. Never returns.
pub fn help_decoding() -> ! {
    POOL.help()
}

struct Pool {
    /// Held by the one whose task the helpers do, until it has the result.
    caller: Mutex<()>,
    state: Mutex<State>,
    /// A task was put up.
    started: Condvar,
    /// The last helper has left the task.
    left: Condvar,
    /// `state.turn` and `state.active`, for those who look again and again
    /// before they go to sleep.
    turn: AtomicU32,
    active: AtomicU32,
}

struct State {
    /// Counts the tasks, so that a helper does each only once.
    turn: u32,
    task: Option<&'static Task<'static>>,
    /// Helpers that are doing the task.
    active: u32,
    /// Whether one of them panicked.
    panicked: bool,
}

/// How often to look for a change before going to sleep. Waking a thread takes
/// longer than most of the waits within a picture and between two of them.
const LOOKS: u32 = 20_000;

/// A helper that has not left its task after this long never will. On
/// WebAssembly a thread that panics just stops where it is.
const PATIENCE: Duration = Duration::from_secs(10);

impl Pool {
    const fn new() -> Self {
        Self {
            caller: Mutex::new(()),
            state: Mutex::new(State {
                turn: 0,
                task: None,
                active: 0,
                panicked: false,
            }),
            started: Condvar::new(),
            left: Condvar::new(),
            turn: AtomicU32::new(0),
            active: AtomicU32::new(0),
        }
    }

    /// No code that can panic runs under the lock.
    fn lock(&self) -> MutexGuard<'_, State> {
        self.state.lock().unwrap_or_else(PoisonError::into_inner)
    }

    fn run(&self, task: &Task<'_>) {
        let _caller = match self.caller.try_lock() {
            Ok(caller) => caller,
            Err(TryLockError::Poisoned(caller)) => caller.into_inner(),
            // The helpers are busy with another decoder.
            Err(TryLockError::WouldBlock) => return task(),
        };
        let mut state = self.lock();
        // SAFETY: helpers get at the task only through `state.task`, under the
        // lock, and count themselves in `state.active` as they do. `Running`
        // takes the task down and waits until that count is zero before this
        // function returns or unwinds, and aborts if it cannot. So nobody
        // holds on to the reference for longer than `task` is borrowed.
        let shared = unsafe { std::mem::transmute::<&Task<'_>, &'static Task<'static>>(task) };
        state.task = Some(shared);
        state.panicked = false;
        state.turn = state.turn.wrapping_add(1);
        self.turn.store(state.turn, Ordering::Release);
        drop(state);
        self.started.notify_all();

        let running = Running(self);
        task();
        drop(running);
        assert!(
            !std::mem::take(&mut self.lock().panicked),
            "a helper panicked"
        );
    }

    fn help(&self) -> ! {
        let mut seen = 0;
        loop {
            look(|| self.turn.load(Ordering::Acquire) != seen);
            let mut state = self.lock();
            while state.turn == seen {
                state = self
                    .started
                    .wait(state)
                    .unwrap_or_else(PoisonError::into_inner);
            }
            seen = state.turn;
            // It is over already when this thread was late to wake up.
            let Some(task) = state.task else {
                continue;
            };
            state.active += 1;
            self.active.store(state.active, Ordering::Release);
            drop(state);
            let _helping = Helping(self);
            task();
        }
    }
}

/// Wait a little for `done`, without going to sleep.
fn look(done: impl Fn() -> bool) {
    for _ in 0..LOOKS {
        if done() {
            return;
        }
        std::hint::spin_loop();
    }
}

/// The task is up. Dropping this takes it down and waits for the helpers.
struct Running<'a>(&'a Pool);

impl Drop for Running<'_> {
    fn drop(&mut self) {
        let pool = self.0;
        // From here on nobody joins in.
        pool.lock().task = None;
        look(|| pool.active.load(Ordering::Acquire) == 0);
        let mut state = pool.lock();
        while state.active != 0 {
            let (next, timeout) = pool
                .left
                .wait_timeout(state, PATIENCE)
                .unwrap_or_else(PoisonError::into_inner);
            state = next;
            if timeout.timed_out() && state.active != 0 {
                std::process::abort();
            }
        }
    }
}

/// A helper is doing the task, until this is dropped.
struct Helping<'a>(&'a Pool);

impl Drop for Helping<'_> {
    fn drop(&mut self) {
        let mut state = self.0.lock();
        state.active -= 1;
        state.panicked |= std::thread::panicking();
        self.0.active.store(state.active, Ordering::Release);
        if state.active == 0 {
            self.0.left.notify_one();
        }
    }
}

#[cfg(test)]
mod tests {
    use std::panic::{catch_unwind, AssertUnwindSafe};
    use std::sync::atomic::AtomicBool;
    use std::sync::Barrier;
    use std::thread;

    use super::*;

    /// A pool with `helpers` threads, which end with the test program.
    fn pool(helpers: usize) -> &'static Pool {
        let pool: &Pool = Box::leak(Box::new(Pool::new()));
        for _ in 0..helpers {
            thread::spawn(|| pool.help());
        }
        pool
    }

    /// Do a task that every thread has to join for it to end.
    fn meet(pool: &Pool, threads: usize) {
        let barrier = Barrier::new(threads);
        pool.run(&|| {
            barrier.wait();
        });
    }

    #[test]
    fn without_helpers_the_caller_does_it_all() {
        let calls = AtomicU32::new(0);
        pool(0).run(&|| {
            calls.fetch_add(1, Ordering::Relaxed);
        });
        assert_eq!(calls.into_inner(), 1);
    }

    /// Also after they went to sleep.
    #[test]
    fn every_helper_joins_in() {
        let pool = pool(3);
        for pause in [0, 0, 20, 0] {
            thread::sleep(Duration::from_millis(pause));
            meet(pool, 4);
        }
    }

    /// What a task borrows is free again, and all of it done, once `run`
    /// returns.
    #[test]
    fn nobody_holds_on_to_a_finished_task() {
        let pool = pool(3);
        for round in 0..2000 {
            let mut items = [0; 40];
            let rest = Mutex::new(items.iter_mut());
            pool.run(&|| loop {
                let item = rest.lock().unwrap().next();
                let Some(item) = item else { break };
                *item += round;
            });
            assert!(items.iter().all(|item| *item == round));
        }
    }

    /// Another decoder, which goes on all the while, does not get to see the
    /// helpers of a task before the caller is through with them.
    #[test]
    fn callers_keep_out_of_the_tasks_of_others() {
        for _ in 0..200 {
            let pool = pool(1);
            let caller = thread::current().id();
            let both = Barrier::new(2);
            let done = AtomicBool::new(false);
            let result = thread::scope(|scope| {
                let result = catch_unwind(AssertUnwindSafe(|| {
                    pool.run(&|| {
                        both.wait();
                        if thread::current().id() == caller {
                            scope.spawn(|| {
                                while !done.load(Ordering::Relaxed) {
                                    pool.run(&|| {});
                                }
                            });
                        } else {
                            thread::sleep(Duration::from_micros(200));
                            panic!("this helper gives up");
                        }
                    })
                }));
                done.store(true, Ordering::Relaxed);
                result
            });
            assert!(result.is_err());
        }
    }

    #[test]
    fn a_task_within_a_task_is_done_alone() {
        let pool = pool(0);
        let calls = AtomicU32::new(0);
        pool.run(&|| {
            pool.run(&|| {
                calls.fetch_add(1, Ordering::Relaxed);
            })
        });
        assert_eq!(calls.into_inner(), 1);
    }

    #[test]
    fn the_panic_of_a_helper_reaches_the_caller() {
        for caller_too in [false, true] {
            let pool = pool(1);
            let caller = thread::current().id();
            let both = Barrier::new(2);
            let result = catch_unwind(AssertUnwindSafe(|| {
                pool.run(&|| {
                    both.wait();
                    assert!(thread::current().id() == caller && !caller_too);
                })
            }));
            assert!(result.is_err());
            // The pool is as good as before, with a helper less.
            meet(pool, 1);
        }
    }
}
