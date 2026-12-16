package sqlserver

import (
	"errors"
	"strings"
	"testing"

	"github.com/neilpeterson/termetry/internal/frame"
)

func TestCheck(t *testing.T) {
	ok := []string{
		"SELECT 1",
		"select * from Jobs;",
		"SELECT 1 ;  ",
		"SELECT 1e5, 0xFF, 1.5, .5, 2E-3, 1e AS x, $1.50 FROM t", // #389
		"SELECT a -- note\r\nFROM t",
		"SELECT a -- note\rFROM t",
		"WITH x AS (SELECT 1 AS a) SELECT * FROM x",
		"(SELECT 1) UNION (SELECT 2)",
		"SELECT 'DELETE FROM t; DROP TABLE t' AS s",
		"SELECT N'It''s; INSERT' AS s",
		`SELECT [Update], [Set]]x], "Drop" FROM t`,
		"SELECT 1 -- DROP TABLE t; EXEC x\n",
		"SELECT /* EXEC /* nested; */ INTO */ 1",
		"SELECT DATE_BUCKET(second, @_grain, FinishedAt) AS time, COUNT(*) FROM Jobs WHERE FinishedAt >= @_start AND FinishedAt < @_end GROUP BY DATE_BUCKET(second, @_grain, FinishedAt)",
		"SELECT TOP 10 * FROM #recent ORDER BY 1 DESC",
		// #354: these words as bracketed names, or alone where a SELECT uses them
		"SELECT [Add], [Receive], [Send], [Open], [Close], [If], [Return], [Print] FROM t",
		`SELECT "Add", [End] AS [Conversation], [Enable], [Trigger] FROM t`,
		"SELECT CASE WHEN a = 1 THEN 'x' END AS state, enable, disable, move, get FROM t",
		"SELECT * FROM t ORDER BY 1 OFFSET 0 ROWS FETCH NEXT 10 ROWS ONLY",
		"SELECT DATEADD(day, 1, OpenedAt), IIF(a = 1, 1, 0) FROM t",
		"SELECT * FROM OPENJSON(@j)",
	}
	for _, s := range ok {
		if err := Check(s); err != nil {
			t.Errorf("Check(%q) = %v, want ok", s, err)
		}
	}
	bad := []struct{ sql, want string }{
		{"UPDATE t SET a = 1", "it starts with UPDATE"},
		{"EXEC sp_who", "it starts with EXEC"},
		{"DECLARE @x int", "it starts with DECLARE"},
		{"SELECT 1; DROP TABLE t", "found a second statement after ;"},
		{"SELECT 1; SELECT 2", "found a second statement after ;"},
		{"SELECT 1 DROP TABLE t", "found DROP"},
		{"select * into t2 from t", "found INTO"},
		{"WITH x AS (SELECT 1 AS a) DELETE FROM x", "found DELETE"},
		{"SELECT * FROM OPENROWSET('SQLNCLI', 'x', 'SELECT 1')", "found OPENROWSET"},
		{"SELECT * FROM OPENQUERY(other, 'SELECT 1')", "found OPENQUERY"},
		{"SELECT 1 WAITFOR DELAY '00:01'", "found WAITFOR"},
		{"SELECT 1 MERGE t USING s ON 1=1 WHEN MATCHED THEN DELETE", "found MERGE"},
		{"SELECT 1 TRUNCATE TABLE t", "found TRUNCATE"},
		{"SELECT 1 GRANT SELECT ON t TO x", "found GRANT"},
		// #354: statements that follow a SELECT without a ;
		{"SELECT 1 DISABLE TRIGGER ALL ON DATABASE", "found DISABLE TRIGGER"},
		{"SELECT 1 ENABLE TRIGGER t ON dbo.x", "found ENABLE TRIGGER"},
		{"SELECT 1 RECEIVE TOP(100) * FROM dbo.q", "found RECEIVE"},
		{"SELECT 1 ADD SIGNATURE TO dbo.p BY CERTIFICATE c", "found ADD"},
		{"SELECT 1 SETUSER 'dbo'", "found SETUSER"},
		{"SELECT 1 RAISERROR('x',10,1) WITH LOG", "found RAISERROR"},
		{"SELECT 1 SEND ON CONVERSATION @h MESSAGE TYPE m", "found SEND"},
		{"SELECT 1 END CONVERSATION @h WITH CLEANUP", "found END CONVERSATION"},
		{"SELECT 1 MOVE CONVERSATION @h TO @g", "found MOVE CONVERSATION"},
		{"SELECT 1 GET CONVERSATION GROUP @g FROM dbo.q", "found GET CONVERSATION"},
		{"SELECT 1 end /* x */ conversation @h", "found END CONVERSATION"},
		{"SELECT 1 REVERT", "found REVERT"},
		{"SELECT 1 OPEN SYMMETRIC KEY k DECRYPTION BY CERTIFICATE c", "found OPEN"},
		{"SELECT 1 CLOSE ALL SYMMETRIC KEYS", "found CLOSE"},
		{"SELECT 1 DEALLOCATE c", "found DEALLOCATE"},
		{"SELECT 1 WHILE 1 = 1 SELECT 1", "found WHILE"},
		{"SELECT 1 IF 1 = 1 SELECT 2", "found IF"},
		{"SELECT 1 GOTO l", "found GOTO"},
		{"SELECT 1 BREAK", "found BREAK"},
		{"SELECT 1 CONTINUE", "found CONTINUE"},
		{"SELECT 1 RETURN", "found RETURN"},
		{"SELECT 1 PRINT 'x'", "found PRINT"},
		{"SELECT 1 READTEXT t.c @p 0 10", "found READTEXT"},
		{"SELECT 1 DUMP DATABASE d TO x", "found DUMP"},
		{"SELECT 1 LOAD DATABASE d FROM x", "found LOAD"},
		// #389: read where the server would
		{"SELECT 1 --\rDROP TABLE t", "found DROP"},
		{"SELECT 1 --\u2028DROP TABLE t", "found DROP"},
		{"SELECT 1eDROP TABLE t", "found DROP"},
		{"SELECT 1.5E+2UPDATE t SET a = 1", "found UPDATE"},
		{"SELECT 0xTRUNCATE TABLE t", "found TRUNCATE"},
		{"SELECT 0x1fUPDATE t SET a = 1", "found UPDATE"},
		{"SELECT .5eWAITFOR DELAY '00:01'", "found WAITFOR"},
		{"", "the query is empty"},
		{"-- only a comment", "the query is empty"},
		{"; ;", "the query is empty"},
		{"(1)", "it doesn't start with SELECT"},
		{"SELECT 'open", "a string isn't closed"},
		{"SELECT [open FROM t", "a [name] isn't closed"},
		{"SELECT 1 /* open", "a /* comment isn't closed"},
	}
	for _, c := range bad {
		err := Check(c.sql)
		if err == nil || !errors.Is(err, ErrNotSelect) || !strings.HasSuffix(err.Error(), c.want) {
			t.Errorf("Check(%q) = %v, want …%s", c.sql, err, c.want)
		}
		if err != nil && !strings.HasPrefix(err.Error(), "only a single SELECT runs: ") {
			t.Errorf("Check(%q) = %q: the message must start with the rule", c.sql, err)
		}
	}
}

func TestUsesGrain(t *testing.T) {
	for s, want := range map[string]bool{
		"SELECT DATE_BUCKET(second, @_grain, t) AS time FROM x": true,
		"SELECT DATE_BUCKET(SECOND, @_GRAIN, t) FROM x":         true,
		"SELECT '@_grain' FROM x":                               false,
		"SELECT 1 -- @_grain":                                   false,
		"SELECT @_grainy FROM x":                                false,
		"SELECT * FROM x WHERE t >= @_start":                    false,
	} {
		if got := UsesGrain(s); got != want {
			t.Errorf("UsesGrain(%q) = %v, want %v", s, got, want)
		}
	}
}

// TestCheckUnicode (#262): a non-ASCII space separates words, so a refused
// word behind one is still found; non-ASCII letters are names; NEXT VALUE
// FOR (a sequence write) is refused.
func TestCheckUnicode(t *testing.T) {
	for sql, ok := range map[string]bool{
		"SELECT 1 DROP TABLE t":                  false,
		"SELECT 1 UPDATE t SET a = 1":            false,
		"SELECT name FROM t":                     true,
		"SELECT café, naïve FROM t":              true,
		"SELECT NEXT VALUE FOR dbo.s":            false,
		"SELECT [next], value FROM t":            true,
		"SELECT 1 /* NEXT VALUE FOR x */ FROM t": true,
	} {
		if err := Check(sql); (err == nil) != ok {
			t.Errorf("%q: %v, want ok %v", sql, err, ok)
		}
	}
}

// TestHarden (#262): settings refuse control characters and a server that
// only contains a placeholder; long text cells are cut.
func TestHarden(t *testing.T) {
	for cfg, ok := range map[string]bool{
		`{"server":"<server>.database.windows.net","database":"d"}`: true,
		`{"server":"evil.example/<server>","database":"d"}`:         false,
		`{"server":"a.database.windows.net","database":"d\n"}`:      true, // trimmed
		`{"server":"a.database.windows.net","database":"d\u0000x"}`: false,
	} {
		if _, err := readSettings([]byte(cfg)); (err == nil) != ok {
			t.Errorf("%s: %v, want ok %v", cfg, err, ok)
		}
	}
	long := strings.Repeat("é", MaxCell+10)
	if got := cell("NVARCHAR", frame.String, long); got != strings.Repeat("é", MaxCell)+"…" {
		t.Errorf("cell not capped: %d bytes", len(got.(string)))
	}
}
