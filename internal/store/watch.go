package store

import "fmt"

// Queries that make the daemon safe to leave running: what survived a
// restart, what the agent has been doing, and how much of it needed a human.

// InterruptStaleRuns marks every run that was still in flight when the
// process stopped. A restart never resumes a half-finished run -- the model
// state is gone and replaying a plan could repeat a protective action -- so
// the run is recorded as `interrupted` and the gap stays visible in the trace.
func (s *Store) InterruptStaleRuns() ([]string, error) {
	ids, err := s.unfinishedRuns()
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	_, err = s.db.Exec(`UPDATE runs SET state='interrupted',
	    error=CASE WHEN COALESCE(error,'')='' THEN 'interrupted by a restart' ELSE error END,
	    finished_at=? WHERE COALESCE(finished_at,'')=''`, now())
	return ids, err
}

func (s *Store) unfinishedRuns() ([]string, error) {
	rows, err := s.db.Query(`SELECT id FROM runs WHERE COALESCE(finished_at,'')='' ORDER BY started_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// FailStuckCommits closes two-phase actions caught mid-commit by a crash.
// They are moved to `failed`, never to `committed`: the card may or may not
// have been frozen, and guessing in either direction would be a lie in the
// ledger. A guardian sees the failed row and decides.
func (s *Store) FailStuckCommits() ([]string, error) {
	ps, err := s.ListPending("committing")
	if err != nil || len(ps) == 0 {
		return nil, err
	}
	var ids []string
	for _, p := range ps {
		if err := s.TransitionPending(p.ID, "committing", "failed", "restart"); err == nil {
			ids = append(ids, p.ID)
		}
	}
	return ids, nil
}

// Stats is the running total the heartbeat reports.
type Stats struct {
	Messages    int   `json:"messages"`
	Runs        int   `json:"runs"`
	Done        int   `json:"done"`
	Failed      int   `json:"failed"`
	Killed      int   `json:"killed"`
	Interrupted int   `json:"interrupted"`
	Scam        int   `json:"scam"`
	Suspicious  int   `json:"suspicious"`
	Safe        int   `json:"safe"`
	TokensIn    int64 `json:"tokens_in"`
	TokensOut   int64 `json:"tokens_out"`
}

func (s *Store) Stats() (Stats, error) {
	var st Stats
	err := s.db.QueryRow(`SELECT
	  (SELECT COUNT(*) FROM messages),
	  (SELECT COUNT(*) FROM runs),
	  (SELECT COUNT(*) FROM runs WHERE state='done'),
	  (SELECT COUNT(*) FROM runs WHERE state='failed'),
	  (SELECT COUNT(*) FROM runs WHERE state='killed'),
	  (SELECT COUNT(*) FROM runs WHERE state='interrupted'),
	  (SELECT COUNT(*) FROM runs WHERE verdict='scam'),
	  (SELECT COUNT(*) FROM runs WHERE verdict='suspicious'),
	  (SELECT COUNT(*) FROM runs WHERE verdict='safe'),
	  (SELECT COALESCE(SUM(tokens_in),0) FROM runs),
	  (SELECT COALESCE(SUM(tokens_out),0) FROM runs)`).
		Scan(&st.Messages, &st.Runs, &st.Done, &st.Failed, &st.Killed, &st.Interrupted,
			&st.Scam, &st.Suspicious, &st.Safe, &st.TokensIn, &st.TokensOut)
	return st, err
}

// Autonomy counts how much of the agent's work needed a person.
//
// One protective action = one ledger row. A row counts as a human tap when a
// person closed it: approved the freeze, rejected it, or undid the action.
// Rows the agent opened and the agent or a timer closed -- and rows still
// standing, which nobody has had to touch -- count as taken alone. The
// machine actors are a closed set, so a new human route cannot quietly start
// being counted as autonomy.
type Autonomy struct {
	Actions   int     `json:"actions"`
	Alone     int     `json:"alone"`
	HumanTaps int     `json:"human_taps"`
	Percent   float64 `json:"percent"`
}

// machineActors are the non-human closers of a ledger row.
const machineActors = `('', 'timer', 'canary', 'restart')`

func (s *Store) Autonomy() (Autonomy, error) {
	var a Autonomy
	err := s.db.QueryRow(`SELECT
	  (SELECT COUNT(*) FROM ledger),
	  (SELECT COUNT(*) FROM ledger WHERE COALESCE(closed_by,'') NOT IN `+machineActors+`
	     AND COALESCE(closed_by,'') NOT LIKE 'kill:%')`).Scan(&a.Actions, &a.HumanTaps)
	if err != nil {
		return a, err
	}
	a.Alone = a.Actions - a.HumanTaps
	if a.Actions > 0 {
		a.Percent = float64(a.Alone) / float64(a.Actions) * 100
	} else {
		a.Percent = 100
	}
	return a, nil
}

// Line renders the counter the dashboard and `kgctl stats` show.
func (a Autonomy) Line() string {
	return fmt.Sprintf("actions taken alone: %d · human taps needed: %d · %.1f%% unattended",
		a.Alone, a.HumanTaps, a.Percent)
}
