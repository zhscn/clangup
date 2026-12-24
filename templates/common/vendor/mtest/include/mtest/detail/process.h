#pragma once

#include <cerrno>
#include <chrono>
#include <cstdio>
#include <cstring>
#include <fcntl.h>
#include <signal.h>
#include <spawn.h>
#include <sys/wait.h>
#include <unistd.h>

#ifdef __APPLE__
#include <crt_externs.h>
#endif

namespace mtest_detail {
using clock = std::chrono::steady_clock;
using milliseconds = std::chrono::milliseconds;

// A successful exit alone cannot distinguish a completed case from exit(0).
inline int worker(int fd, const void *entry, bool (*invoke)(const void *)) {
  if (fcntl(fd, F_SETFD, FD_CLOEXEC) < 0)
    return 2;
  const char result = invoke(entry) ? 'P' : 'F';
  ssize_t n;
  do {
    n = write(fd, &result, 1);
  } while (n < 0 && errno == EINTR);
  close(fd);
  return n == 1 ? 0 : 2;
}

inline int spawn(pid_t &pid, char **args, int reader) {
  posix_spawnattr_t attr;
  int err = posix_spawnattr_init(&attr);
  if (err)
    return err;
  posix_spawn_file_actions_t actions;
  err = posix_spawn_file_actions_init(&actions);
  if (!err) {
    err = posix_spawn_file_actions_addclose(&actions, reader);
    if (!err)
      err = posix_spawnattr_setflags(&attr, POSIX_SPAWN_SETPGROUP);
    if (!err)
      err = posix_spawnattr_setpgroup(&attr, 0);
#ifdef __APPLE__
    char **env = *_NSGetEnviron();
#else
    char **env = environ;
#endif
    if (!err)
      err = posix_spawnp(&pid, args[0], &actions, &attr, args, env);
    posix_spawn_file_actions_destroy(&actions);
  }
  posix_spawnattr_destroy(&attr);
  return err;
}

inline bool wait_for(pid_t pid, milliseconds limit, int reader) {
  const auto deadline = clock::now() + limit;
  int status;
  bool timed_out = false;
  for (;;) {
    const pid_t done =
        waitpid(pid, &status, limit.count() && !timed_out ? WNOHANG : 0);
    if (done == pid)
      break;
    if (done < 0) {
      if (errno == EINTR)
        continue;
      std::perror("mtest: waitpid");
      return false;
    }
    if (clock::now() >= deadline) {
      timed_out = true;
      std::fprintf(stderr, "mtest: timeout after %lld ms\n",
                   static_cast<long long>(limit.count()));
      if (kill(-pid, SIGKILL) < 0)
        kill(pid, SIGKILL);
    } else {
      usleep(1000);
    }
  }
  if (timed_out)
    return false;
  if (WIFSIGNALED(status)) {
    std::fprintf(stderr, "mtest: terminated by signal %d\n", WTERMSIG(status));
    return false;
  }
  // A forked descendant may still have a copy of the writer.
  char result;
  ssize_t n;
  do {
    n = read(reader, &result, 1);
  } while (n < 0 && errno == EINTR);
  if (WEXITSTATUS(status) || n != 1 || (result != 'P' && result != 'F')) {
    std::fprintf(stderr,
                 "mtest: worker exited with status %d without a valid result\n",
                 WEXITSTATUS(status));
    return false;
  }
  return result == 'P';
}

inline bool isolate(char *program, unsigned slot, milliseconds limit) {
  int channel[2];
  if (pipe(channel) < 0) {
    std::perror("mtest: pipe");
    return false;
  }
  char index[32], writer[32], mode[] = "--mtest-worker";
  std::snprintf(index, sizeof(index), "%u", slot);
  std::snprintf(writer, sizeof(writer), "%d", channel[1]);
  char *args[] = {program, mode, index, writer, nullptr};
  pid_t pid;
  int err = fcntl(channel[0], F_SETFL, O_NONBLOCK) < 0
                ? errno
                : spawn(pid, args, channel[0]);
  close(channel[1]);
  if (err)
    std::fprintf(stderr, "mtest: cannot launch worker: %s\n",
                 std::strerror(err));
  bool passed = !err && wait_for(pid, limit, channel[0]);
  close(channel[0]);
  return passed;
}
} // namespace mtest_detail
