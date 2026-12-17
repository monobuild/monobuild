package main

import (
	"errors"
	"fmt"
	"strings"
	"sync"
)

// choose returns the daemon for the build of dir. With one daemon it connects to it. With more, it asks all of them
// at the same time and takes, of those that answer with a compatible version and can run the build, the one with the
// fewest unmet configurations (only with --skip-unmet), then the fewest waiting builds; on a tie the first in the list.
func choose(dir string, o Options) (connection, error) {
	list, err := endpoints(o)
	if err != nil || len(list) == 1 {
		if err != nil {
			return connection{}, err
		}
		return connect(list[0], o.DaemonToken)
	}
	daemons := make([]connection, len(list))
	errs := make([]error, len(list))
	var wg sync.WaitGroup
	for i, e := range list {
		wg.Go(func() { daemons[i], errs[i] = connect(e, o.DaemonToken) })
	}
	wg.Wait()

	best, bestUnmet := -1, 0
	var reasons []string
	for i, d := range daemons {
		if errs[i] != nil {
			reasons = append(reasons, errs[i].Error())
			continue
		}
		skipped := unmet(dir, o, d.info.Labels)
		if len(skipped) > 0 && !o.SkipUnmet {
			reasons = append(reasons, fmt.Sprintf("daemon at %s: %v", d.address, checkLabels(dir, o, d.info.Labels)))
			continue
		}
		if best < 0 || len(skipped) < bestUnmet || len(skipped) == bestUnmet && d.load() < daemons[best].load() {
			best, bestUnmet = i, len(skipped)
		}
	}
	if best < 0 {
		return connection{}, errors.New("no daemon can run the build:\n  " + strings.Join(reasons, "\n  "))
	}
	return daemons[best], nil
}

// load is the number of builds that would wait before a new build; negative if slots are free
func (d connection) load() int {
	return d.info.Running + d.info.Queued - d.info.MaxBuilds
}

// localDaemon returns the first daemon of o on this machine, for the watches of the daemon
func localDaemon(o Options) (connection, error) {
	list, err := endpoints(o)
	if err != nil {
		return connection{}, err
	}
	for _, e := range list {
		if !e.Remote() {
			return connect(e, o.DaemonToken)
		}
	}
	return connection{}, errors.New("only the local daemon has watches; a watch with a remote daemon runs in the foreground and Ctrl+C ends it")
}
