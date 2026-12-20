// Grammar1 — ClickHouse SELECT parser with keywordForAlias eliminated.
//
// This grammar accepts the full ClickHouse SELECT surface area (including all
// syntactic sugar like expr::Type, [1,2], t.1, DATE 'str', etc.), plus the
// INSERT INTO … SELECT wrapper (ADR-0181 §SD8 — SELECT source only; no
// VALUES, no FORMAT data clause, no CTAS).
//
// The keywordForAlias rule is removed entirely. Bare (non-AS) aliases accept
// only IDENTIFIER tokens. Keyword aliases require the AS prefix:
//
//   SELECT a x           -- OK (x is IDENTIFIER)
//   SELECT a AS desc     -- OK (AS + identifier, identifier includes keywords)
//   SELECT a desc        -- parse error (desc is a keyword token, not IDENTIFIER)
//   FROM t t1            -- OK
//   FROM t AS system     -- OK
//   FROM t system        -- parse error
//
// This eliminates ALL keyword-as-alias ambiguities at the grammar level:
//   - ORDER BY a DESC    — always direction, never alias
//   - OVER (ORDER BY a ROWS BETWEEN ...) — ROWS always starts a frame clause
//   - INTERVAL 1 DAY     — DAY always an interval unit, never alias
//   - ORDER BY a COLLATE 'en' — COLLATE is always collation, never alias
//
// Original: Copyright (c) 2016-2025 ClickHouse Inc see LICENSE
// Modifications: Copyright (c) 2026 Panos Stergiotis, Apache 2.0

parser grammar ClickHouseParserGrammar1;

options {
    tokenVocab = ClickHouseLexer;
}

// Top-level statements
queryStmt: query (FORMAT identifierOrNull)? (SEMICOLON)? EOF
         | insertStmt;
query: setStmt* selectUnionStmt;
multiQuery: query+ EOF;

// INSERT wrapper — ADR-0181 §SD8 (Update 2026-08-15), ported from the
// upstream utils/antlr lineage trimmed to the decided scope: a SELECT
// source only. The alternatives deliberately absent from the port: the
// VALUES and FORMAT data clauses carry data rather than authoring, and the
// FUNCTION target arm has no leeway meaning. The alternative is unlabeled
// so QueryStmtContext keeps its type — existing consumers see the same
// context with Query() nil-able. The leading setStmt* is this grammar's own
// established deviation, mirrored from `query`: the SET parameter prelude
// rides in front of the statement it configures (a filtered INSERT needs
// its `{name:Type}` bindings exactly like a filtered SELECT).
insertStmt: setStmt* INSERT INTO TABLE? tableIdentifier columnsClause? selectUnionStmt (SEMICOLON)? EOF;
columnsClause: LPAREN nestedIdentifier (COMMA nestedIdentifier)* RPAREN;

// CTE / WITH-clause shared item — accepts either a named subquery (CTE) or a
// scalar/column expression with alias. ClickHouse permits both forms in a
// single WITH clause and even in mixed order; the grammar uses a single
// withItem rule so the parser does not need to commit to one form per WITH.
withItem
    : namedQuery                                                                   # WithItemNamedQuery
    | columnsExpr                                                                  # WithItemColumnsExpr
    ;

// CTE statement — an optional prefix on `selectUnionStmt`, which is the node it
// actually scopes: a leading WITH covers every arm of the union, not only the
// first. `ctes` is the single rule in this grammar that accepts a WITH; a
// non-first arm reaches it through `selectUnionStmtItem`, and a parenthesised
// or subquery statement through its own `selectUnionStmt`. No decision ever has
// to choose between two rules that could consume the same WITH.
//
// That last property is the point (ADR-0196 §SD5). Until then `ctes` sat on
// `query` while a second rule, `withClause`, carried a byte-identical
// right-hand side on `selectStmt`. Both were reachable at a leading WITH and
// derived it identically, so ANTLR could only separate them by simulating to
// the end of the clause under full-context LL — a prediction it never writes to
// the DFA and therefore repeats on every parse. That one decision was 98.2% of
// all full-context prediction work and cost ~95 ms on a 9 KB statement.
//
// Nothing was given up for it. The three positions a WITH may open —
// statement head, non-first union arm, parenthesised or subquery statement —
// all reach this one rule, and each is its own LL(1) decision because each is
// preceded by a distinct token (nothing, a set operator, or a paren).
//
// RECURSIVE applies to the whole clause (ClickHouse ≥ 24.4 recursive CTEs);
// ANTLR's adaptive prediction keeps a CTE *named* `recursive` unambiguous
// (RECURSIVE followed by AS is a name, followed by an identifier it is the
// modifier).
ctes
    : WITH RECURSIVE? withItem (COMMA withItem)*
    ;

// MATERIALIZED after AS asks the server to evaluate the common table
// expression once and keep its rows for every reference (ClickHouse reads
// the keyword there and nowhere else: not ahead of the name or of AS, and
// there is no NOT MATERIALIZED). It is part of the definition, not sugar,
// and canonical form keeps it. MATERIALIZED is a keyword that is also a
// name, so `1 AS materialized` stays a scalar item with that alias.
namedQuery
    : name=identifier (columnAliases)? AS MATERIALIZED? LPAREN query RPAREN
    ;

columnAliases
    : LPAREN identifier (COMMA identifier)* RPAREN
    ;

// SELECT statement

// The `ctes?` prefix is this grammar's only WITH — see the ctes rule.
selectUnionStmt: ctes? selectStmtWithParens selectUnionStmtItem*;
// A non-first arm may open its own WITH, scoped forward from that arm (which
// is ClickHouse's live-verified behaviour). It reuses `ctes`, and it is a
// second *position* rather than a second rule: the decision here follows the
// UNION/EXCEPT/INTERSECT operator, so no single decision ever has to choose
// between this clause and the one on selectUnionStmt. That distinction is the
// whole of ADR-0196 §SD5 — the retired `withClause` rule was identical to
// `ctes` and reachable at the *same* position as it.
selectUnionStmtItem: (( UNION | EXCEPT | INTERSECT ) ( ALL | DISTINCT )? ctes? selectStmtWithParens);
selectStmtWithParens: selectStmt | (LPAREN selectUnionStmt RPAREN);
selectStmt:
    projectionClause
    fromClause?
    arrayJoinClause*
    windowClause?
    qualifyClause?
    prewhereClause?
    whereClause?
    groupByClause?
    havingClause?
    orderByClause?
    limitByClause?
    limitClause?
    settingsClause?
    ;

projectionClause : SELECT DISTINCT? topClause? columnExprList projectionExceptClause?;
projectionExceptClause : EXCEPT staticOrDynamicColumnSelection;
// COLUMNS is a keyword that is also a name (see the keyword rule), so
// `EXCEPT COLUMNS('re')` could start either list; the dynamic one comes first
// and wins.
staticOrDynamicColumnSelection
    : dynamicColumnSelection               # DynamicColumnList
    | identifier (COMMA identifier)*       # StaticColumnList;
dynamicColumnSelection
    : COLUMNS LPAREN STRING_LITERAL RPAREN;
topClause: TOP DECIMAL_LITERAL (WITH TIES)?;
fromClause: FROM joinExpr;
// A FROM may be followed by several ARRAY JOIN clauses, each LEFT, INNER or
// plain; each unfolds over the rows the one before it made, which is not what
// one clause listing all the arrays does (that one walks them in step), so
// the clauses are kept apart. ClickHouse also takes a JOIN after an ARRAY
// JOIN; this grammar keeps every JOIN inside the fromClause, ahead of the
// first ARRAY JOIN.
arrayJoinClause: (LEFT | INNER)? ARRAY JOIN columnExprList;
windowClause: WINDOW identifier AS LPAREN windowExpr RPAREN;
qualifyClause: QUALIFY columnExpr;
prewhereClause: PREWHERE columnExpr;
whereClause: WHERE columnExpr;
groupByClause: GROUP BY ((CUBE | ROLLUP) LPAREN columnExprList RPAREN | columnExprList) (WITH (CUBE | ROLLUP))? (WITH TOTALS)?;
havingClause: HAVING columnExpr;
interpolateExprs : (columnExpr (AS columnExpr)?) (COMMA columnExpr (AS columnExpr)?)*;
orderByClause: ORDER BY orderExprList (WITH FILL (FROM columnExpr)? (TO columnExpr)? (STEP columnExpr)? (STALENESS columnExpr)?
                                      (INTERPOLATE interpolateExprs)?)?;
limitByClause: LIMIT limitExpr BY columnExprList;
limitClause: LIMIT limitExpr (WITH TIES)?;
settingsClause: SETTINGS settingExprList;

joinExpr
    : joinExpr (GLOBAL | LOCAL)? joinOp? JOIN joinExpr joinConstraintClause  # JoinExprOp
    | joinExpr joinOpCross joinExpr                                          # JoinExprCrossOp
    | tableExpr FINAL? sampleClause?                                         # JoinExprTable
    | LPAREN joinExpr RPAREN                                                 # JoinExprParens
    ;
joinOp
    : ((ALL | ANY | ASOF)? INNER | INNER (ALL | ANY | ASOF)? | (ALL | ANY | ASOF))  # JoinOpInner
    | ( (SEMI | ALL | ANTI | ANY | ASOF)? (LEFT | RIGHT) OUTER?
      | (LEFT | RIGHT) OUTER? (SEMI | ALL | ANTI | ANY | ASOF)?
      )                                                                             # JoinOpLeftRight
    | ((ALL | ANY)? FULL OUTER? | FULL OUTER? (ALL | ANY)?)                         # JoinOpFull
    ;
joinOpCross
    : (GLOBAL|LOCAL)? CROSS JOIN
    | COMMA
    ;
joinConstraintClause
    : ON columnExprList
    | USING LPAREN columnExprList RPAREN
    | USING columnExprList
    ;

sampleClause: SAMPLE ratioExpr (OFFSET ratioExpr)?;
limitExpr: columnExpr ((COMMA | OFFSET) columnExpr)?;
orderExprList: orderExpr (COMMA orderExpr)*;
orderExpr: columnExpr (ASCENDING | DESCENDING | DESC)? (NULLS (FIRST | LAST))? (COLLATE STRING_LITERAL)?;
ratioExpr: numberLiteral (SLASH numberLiteral)?;
settingExprList: settingExpr (COMMA settingExpr)*;
settingExpr: identifier EQ_SINGLE settingValue;

settingValue
    : literal                                                              # SettingLiteral
    | LBRACKET RBRACKET                                                    # SettingEmptyArray
    | LBRACKET settingValue (COMMA settingValue)* RBRACKET                 # SettingArray
    | LPAREN settingValue COMMA settingValue (COMMA settingValue)* RPAREN  # SettingTuple
    | identifier LPAREN RPAREN                                             # SettingFunctionEmpty
    | identifier LPAREN settingValue (COMMA settingValue)* RPAREN          # SettingFunction
    ;

windowExpr: winPartitionByClause? winOrderByClause? winFrameClause?;
winPartitionByClause: PARTITION BY columnExprList;
winOrderByClause: ORDER BY orderExprList;
winFrameClause: (ROWS | RANGE) winFrameExtend;
winFrameExtend
    : winFrameBound                             # frameStart
    | BETWEEN winFrameBound AND winFrameBound   # frameBetween
    ;
winFrameBound: (CURRENT ROW | UNBOUNDED PRECEDING | UNBOUNDED FOLLOWING | numberLiteral PRECEDING | numberLiteral FOLLOWING);


// SET statement

setStmt: SET settingExprList SEMICOLON;

// Columns

columnTypeExpr
    : identifier                                                                             # ColumnTypeExprSimple   // UInt64
    | identifier LPAREN identifier columnTypeExpr (COMMA identifier columnTypeExpr)* RPAREN  # ColumnTypeExprNested   // Nested
    | identifier LPAREN enumValue (COMMA enumValue)* RPAREN                                  # ColumnTypeExprEnum     // Enum
    | identifier LPAREN columnTypeExpr (COMMA columnTypeExpr)* RPAREN                        # ColumnTypeExprComplex  // Array, Tuple
    | identifier LPAREN columnExprList? RPAREN                                               # ColumnTypeExprParam    // FixedString(N)
    ;
columnExprList: columnsExpr (COMMA columnsExpr)*;
columnsExpr
    : (tableIdentifier DOT)? ASTERISK  # ColumnsExprAsterisk
    | LPAREN selectUnionStmt RPAREN    # ColumnsExprSubquery
    | columnExpr                       # ColumnsExprColumn
    ;
columnExpr
    : CASE columnExpr? (WHEN columnExpr THEN columnExpr)+ (ELSE columnExpr)? END          # ColumnExprCase
    | CAST LPAREN columnExpr AS columnTypeExpr RPAREN                                     # ColumnExprCast
    | columnExpr DOUBLE_COLON columnTypeExpr                                              # ColumnExprCast
    | DATE STRING_LITERAL                                                                 # ColumnExprDate
    | EXTRACT LPAREN interval FROM columnExpr RPAREN                                      # ColumnExprExtract
    | INTERVAL columnExpr interval                                                        # ColumnExprInterval
    | SUBSTRING LPAREN columnExpr FROM columnExpr (FOR columnExpr)? RPAREN                # ColumnExprSubstring
    | TIMESTAMP STRING_LITERAL                                                            # ColumnExprTimestamp
    | TRIM LPAREN (BOTH | LEADING | TRAILING) STRING_LITERAL FROM columnExpr RPAREN       # ColumnExprTrim
    // COLUMNS is a keyword that is also a name (`AS columns`, `system.columns`),
    // so `COLUMNS('re')` also matches the function-call alternatives below.
    // Ambiguity resolves to the lowest alternative, so the dynamic selection
    // must stay ahead of them.
    | dynamicColumnSelection                                                              # ColumnExprDynamic
    // `EXISTS (query)`, also written `exists(query)`: the one call whose
    // parentheses hold a query instead of arguments. EXISTS is a keyword that
    // is also a name, so `exists(SELECT x)` matches the call alternatives
    // below as well, with `SELECT` read as a column and `x` as its alias;
    // this alternative is ahead of them so that a query is read as a query,
    // and the tables it names are tables. ClickHouse holds it as the call
    // `exists((query))`, which CanonicalizeSugar writes.
    | EXISTS LPAREN selectUnionStmt RPAREN                                                # ColumnExprExists
    // NOT is a keyword that is also a name, so `NOT (a) = 1` would match the
    // call alternatives as `NOT(a)` compared with 1. ClickHouse reads NOT
    // ahead of a parenthesis as the operator, over all of `(a) = 1`, whatever
    // the case or spacing; a call of that name is written quoted. The
    // predicates leave a bare NOT to ColumnExprNot below.
    | {p.GetTokenStream().LA(1) != ClickHouseParserGrammar1NOT}? identifier (LPAREN columnExprList? RPAREN) filterClause? OVER LPAREN windowExpr RPAREN  # ColumnExprWinFunction
    | {p.GetTokenStream().LA(1) != ClickHouseParserGrammar1NOT}? identifier (LPAREN columnExprList? RPAREN) filterClause? OVER identifier                # ColumnExprWinFunctionTarget
    | {p.GetTokenStream().LA(1) != ClickHouseParserGrammar1NOT}? identifier (LPAREN columnExprList? RPAREN)? LPAREN DISTINCT? columnArgList? RPAREN filterClause?  # ColumnExprFunction
    | literal                                                                             # ColumnExprLiteral
    | paramSlot                                                                           # ColumnExprParamSlot

    | columnExpr LBRACKET columnExpr RBRACKET                                             # ColumnExprArrayAccess
    | columnExpr DOT DECIMAL_LITERAL                                                      # ColumnExprTupleAccess
    | columnExpr DOT identifier                                                           # ColumnExprTupleAccessNamed
    | DASH columnExpr                                                                     # ColumnExprNegate
    | columnExpr ( ASTERISK
                 | SLASH
                 | PERCENT
                 ) columnExpr                                                             # ColumnExprPrecedence1
    | columnExpr ( PLUS
                 | DASH
                 | CONCAT
                 ) columnExpr                                                             # ColumnExprPrecedence2
    | columnExpr ( EQ_DOUBLE
                 | EQ_SINGLE
                 | NOT_EQ
                 | LE
                 | GE
                 | LT
                 | GT
                 | GLOBAL? NOT? IN
                 | NOT? (LIKE | ILIKE)
                 ) columnExpr                                                             # ColumnExprPrecedence3
    | columnExpr IS NOT? NULL_SQL                                                         # ColumnExprIsNull
    | NOT columnExpr                                                                      # ColumnExprNot
    | columnExpr AND columnExpr                                                           # ColumnExprAnd
    | columnExpr OR columnExpr                                                            # ColumnExprOr
    | columnExpr NOT? BETWEEN columnExpr AND columnExpr                                   # ColumnExprBetween
    | <assoc=right> columnExpr QUERY columnExpr COLON columnExpr                          # ColumnExprTernaryOp
    | columnExpr (alias | AS identifier)                                                  # ColumnExprAlias

    | (tableIdentifier DOT)? ASTERISK                                                     # ColumnExprAsterisk
    | LPAREN selectUnionStmt RPAREN                                                       # ColumnExprSubquery
    | LPAREN columnExpr RPAREN                                                            # ColumnExprParens
    | LPAREN columnExprList RPAREN                                                        # ColumnExprTuple
    | LBRACKET columnExprList? RBRACKET                                                   # ColumnExprArray
    | columnIdentifier                                                                    # ColumnExprIdentifier
    ;
// `f(args) FILTER (WHERE c)` is the aggregate filter. ClickHouse accepts it
// after a call, parametric or not, and before OVER, never after it; its own
// parser rewrites it to the -If combinator, `fIf(args, c)`, which
// CanonicalizeSugar mirrors. The clause is a rule of its own so that its
// parentheses are not tokens of the call.
filterClause: FILTER LPAREN WHERE columnExpr RPAREN;
columnArgList: columnArgExpr (COMMA columnArgExpr)*;
columnArgExpr: columnLambdaExpr | columnExpr;
columnLambdaExpr:
    ( LPAREN identifier (COMMA identifier)* RPAREN
    |        identifier (COMMA identifier)*
    )
    ARROW columnExpr
    ;
columnIdentifier: (columnQualifier DOT)? nestedIdentifier;
// columnQualifier spells tableIdentifier again on purpose (ADR-0304):
// SLL prediction leaves a rule through every place the rule is invoked, so a
// shared tableIdentifier let `t.c` in a projection be read as `db.table`
// whenever a FROM-clause continuation (`,` `)` WHERE JOIN …) could follow it.
// Only DOT follows columnQualifier, which makes the decision SLL-exact.
columnQualifier: (databaseIdentifier DOT)? (identifier | paramSlot);
nestedIdentifier: identifier (DOT identifier)?;

// Tables

tableExpr
    : tableIdentifier                    # TableExprIdentifier
    | tableFunctionExpr                  # TableExprFunction
    | LPAREN selectUnionStmt RPAREN      # TableExprSubquery
    | tableExpr (alias | AS identifier)  # TableExprAlias
    ;
tableFunctionExpr: identifier LPAREN tableArgList? RPAREN;
// A paramSlot is admitted in table position because ClickHouse substitutes
// `{name:Identifier}` there — `FROM {db:Identifier}.facts`, `FROM {t:Identifier}`.
// Without it a query parameterised on its database or table cannot be parsed at
// all, so an applet carrying one never mounts. Consumers must treat
// `Identifier()` as optional here and fall back to `GetText()`.
tableIdentifier: (databaseIdentifier DOT)? (identifier | paramSlot);
tableArgList: tableArgExpr (COMMA tableArgExpr)*;
// The columnExpr alternative admits expression arguments — row tuples
// `values('a UInt8, b UInt8', (1, 2))`, arrays, arithmetic, function calls —
// which ClickHouse accepts (table-function args are expressions server-side)
// but the inherited grammar rejected. It is deliberately LAST: earlier
// alternatives keep the historical CST shapes (identifier args stay
// nestedIdentifier, nested calls stay tableFunctionExpr, scalar literals stay
// literal — consumers key on those accessors), so only previously-rejected
// inputs reach it. Grammar2 needs no counterpart: the expressions parse as
// ordinary column contexts, so CanonicalizeConstructors' existing rules lower
// tuples/arrays to tuple(…)/array(…) calls, which both grammars accept as
// nested table functions.
// A bare query — `view(SELECT …)` — is the FIRST alternative, so it wins
// wherever an argument reads both as a query and as something else. Read as
// an expression, `SELECT x` is the column `SELECT` with the alias `x`, which
// is not what `view` means, and the canonical form of the query reads back
// only as a query: its identifiers are quoted, so a leading SELECT or WITH
// there is always the keyword. ClickHouse reads a `view` argument the same
// way. It differs for other functions, where it reads a bare SELECT keyword
// as a name (`numbers(SELECT - 1)`) and refuses `f(SELECT x)`; here both are
// queries. A parenthesised query, `f((SELECT …))`, is a query too rather than
// columnExpr's scalar subquery; scopes treat the two alike.
tableArgExpr
    : selectUnionStmt
    | nestedIdentifier
    | tableFunctionExpr
    | literal
    | columnExpr
    ;

// Databases

databaseIdentifier: identifier | paramSlot;

// Basics
paramSlot: (LBRACE identifier COLON columnTypeExpr RBRACE);
floatingLiteral
    : FLOATING_LITERAL
    | DOT (DECIMAL_LITERAL | OCTAL_LITERAL)
    | DECIMAL_LITERAL DOT (DECIMAL_LITERAL | OCTAL_LITERAL)?
    ;
numberLiteral: (PLUS | DASH)? (floatingLiteral | OCTAL_LITERAL | DECIMAL_LITERAL | HEXADECIMAL_LITERAL | INF | NAN_SQL);
literal
    : numberLiteral
    | STRING_LITERAL
    | NULL_SQL
    | JSON_TRUE
    | JSON_FALSE
    ;
interval: SECOND | MINUTE | HOUR | DAY | WEEK | MONTH | QUARTER | YEAR;
keyword
    : AFTER | ALIAS | ALL | ALTER | AND | ANTI | ANY | ARRAY | AS | ASCENDING | ASOF | AST | ASYNC | ATTACH | BETWEEN | BOTH | BY | CASE
    | CAST | CHECK | CLEAR | CLUSTER | CODEC | COLLATE | COLUMN | COLUMNS | COMMENT | CONSTRAINT | CREATE | CROSS | CUBE | CURRENT | DATABASE
    | DATABASES | DATE | DEDUPLICATE | DEFAULT | DELAY | DELETE | DESCRIBE | DESC | DESCENDING | DETACH | DICTIONARIES | DICTIONARY | DISK
    | DISTINCT | DISTRIBUTED | DROP | ELSE | END | ENGINE | EVENTS | EXISTS | EXPLAIN | EXPRESSION | EXTRACT | FETCHES | FILTER | FINAL | FIRST
    | FLUSH | FOR | FOLLOWING | FORMAT | FREEZE | FROM | FULL | FUNCTION | GLOBAL | GRANULARITY | GROUP | HAVING | HIERARCHICAL | ID
    | IF | ILIKE | IN | INDEX | INJECTIVE | INNER | INSERT | INTERVAL | INTO | IS | IS_OBJECT_ID | JOIN | JSON_FALSE | JSON_TRUE | KEY
    | KILL | LAST | LAYOUT | LEADING | LEFT | LIFETIME | LIKE | LIMIT | LIVE | LOCAL | LOGS | MATERIALIZE | MATERIALIZED | MAX | MERGES
    | MIN | MODIFY | MOVE | MUTATION | NO | NOT | NULLS | OFFSET | ON | OPTIMIZE | OR | ORDER | OUTER | OUTFILE | OVER | PARTITION
    | POPULATE | PRECEDING | PREWHERE | PRIMARY | RANGE | RECURSIVE | RELOAD | REMOVE | RENAME | REPLACE | REPLICA | REPLICATED | RIGHT | ROLLUP | ROW
    | ROWS | SAMPLE | SELECT | SEMI | SENDS | SET | SETTINGS | SHOW | SOURCE | START | STOP | SUBSTRING | SYNC | SYNTAX | SYSTEM | TABLE
    | TABLES | TEMPORARY | TEST | THEN | TIES | TIMEOUT | TIMESTAMP | TOTALS | TRAILING | TRIM | TRUNCATE | TO | TOP | TTL | TYPE
    | UNBOUNDED | UNION | UPDATE | USE | USING | UUID | VALUES | VIEW | VOLUME | WATCH | WHEN | WHERE | WINDOW | WITH | FILL | STEP
    | STALENESS | INTERPOLATE | INTERSECT | EXCEPT
    ;

// ==========================================================================
// alias — IDENTIFIER only, no keywordForAlias.
//
// Bare aliases (without AS) accept only IDENTIFIER tokens.
// Keyword aliases require the AS prefix: SELECT a AS desc, FROM t AS system.
//
// This is the single change that eliminates ALL keyword-as-alias ambiguities.
// The original grammar comment noted: "|interval| can't be an alias, otherwise
// 'INTERVAL 1 SOMETHING' becomes ambiguous." The same principle now applies
// to all keywords uniformly.
//
// FILTER is the one exception: the word became a token only for the
// aggregate filter, and ClickHouse still reads `SELECT 1 filter` and
// `FROM t filter` as aliases. After a call, `FILTER (` starts the clause.
// ==========================================================================
alias: IDENTIFIER | FILTER;
identifier: IDENTIFIER | interval | keyword;
identifierOrNull: identifier | NULL_SQL;
enumValue: STRING_LITERAL EQ_SINGLE numberLiteral;
