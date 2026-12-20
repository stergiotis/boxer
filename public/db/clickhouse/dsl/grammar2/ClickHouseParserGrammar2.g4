// Grammar2 — ClickHouse SELECT parser for canonical/normalized SQL only.
//
// This grammar is the input grammar for the CST→AST conversion pass. It accepts
// ONLY the canonical form of each construct. Non-canonical forms cause parse
// errors, serving as a structural guarantee that the normalization pipeline
// has done its job.
//
// === Identifier normalization ===
//
// All identifiers are double-quoted IDENTIFIER tokens:
//   col → "col", `col` → "col", keyword-as-name → "keyword"
// The identifier rule is a single terminal: IDENTIFIER.
//
// === Removed columnExpr alternatives ===
//
//   ColumnExprCast        — CAST(e AS T), e::T  → CAST(e, 'T')
//   ColumnExprCase        — CASE ... END        → caseWithExpression() / caseWithoutExpression()
//   ColumnExprDate        — DATE 'str'           → toDate('str')
//   ColumnExprTimestamp    — TIMESTAMP 'str'      → toDateTime('str')
//   ColumnExprExtract     — EXTRACT(X FROM e)    → extract(e, 'X')
//   ColumnExprSubstring   — SUBSTRING(e FROM ..) → substring(e, n, m)
//   ColumnExprTrim        — TRIM(BOTH s FROM e)  → trimBoth(e, s)
//   ColumnExprArrayAccess — e[i]                 → arrayElement(e, i)
//   ColumnExprTupleAccess — e.N                  → tupleElement(e, N)
//   ColumnExprArray       — [1,2,3]              → array(1,2,3)
//   ColumnExprTuple       — (1,2,3)              → tuple(1,2,3)
//   ColumnExprTernaryOp   — a ? b : c            → if(a, b, c)
//
// === Removed from top level ===
//
//   INTO OUTFILE, WITH FILL / INTERPOLATE, multiQuery
//
// === JOIN canonicalization ===
//
//   Keyword order: strictness before direction (ALL LEFT, not LEFT ALL)
//   Comma join removed (use CROSS JOIN)
//   USING requires parentheses
//   OUTER keyword removed (LEFT = LEFT OUTER)
//
// === Operator canonicalization ===
//
//   == removed (use = only)
//
// Original: Copyright (c) 2016-2025 ClickHouse Inc see LICENSE
// Modifications: Copyright (c) 2025 Panos Stergiotis, Apache 2.0

parser grammar ClickHouseParserGrammar2;

options {
    tokenVocab = ClickHouseLexer;
}

// Top-level statements
queryStmt: query (FORMAT (IDENTIFIER | NULL_SQL))? (SEMICOLON)? EOF
         | insertStmt;
query: setStmt* selectUnionStmt;

// INSERT wrapper — ADR-0181 §SD8 (Update 2026-08-15), the canonical mirror
// of grammar1's rule. The TABLE noise word is absent: canonical form keeps
// one spelling per statement, and INTO already carries the meaning. The
// setStmt* prelude mirrors `query`'s, as in grammar1.
insertStmt: setStmt* INSERT INTO tableIdentifier columnsClause? selectUnionStmt (SEMICOLON)? EOF;
columnsClause: LPAREN nestedIdentifier (COMMA nestedIdentifier)* RPAREN;

// CTE / WITH-clause shared item — see grammar1's withItem comment. Grammar2
// (the canonical form) keeps the same shape so canonicalised SQL can mix
// scalar aliases and CTE definitions in one WITH clause.
withItem
    : namedQuery                                                                   # WithItemNamedQuery
    | columnsExpr                                                                  # WithItemColumnsExpr
    ;

// CTE statement — an optional prefix on `selectUnionStmt`, the node it scopes,
// and the only rule here that accepts a WITH. See grammar1's ctes comment for
// why there is exactly one (ADR-0196 §SD5): the duplicate `withClause` rule on
// `selectStmt` made a leading WITH ambiguous and cost ~95 ms on a 9 KB parse.
// Grammar2 carried the identical duplication and the identical cost.
//
// RECURSIVE applies to the whole clause; canonical form keeps it verbatim (it
// is semantics, not sugar).
ctes
    : WITH RECURSIVE? withItem (COMMA withItem)*
    ;

// MATERIALIZED is part of the definition (see grammar1's namedQuery);
// canonical form keeps it verbatim.
namedQuery
    : name=IDENTIFIER (columnAliases)? AS MATERIALIZED? LPAREN query RPAREN
    ;

columnAliases
    : LPAREN IDENTIFIER (COMMA IDENTIFIER)* RPAREN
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
staticOrDynamicColumnSelection
    : IDENTIFIER (COMMA IDENTIFIER)*       # StaticColumnList
    | dynamicColumnSelection               # DynamicColumnList;
dynamicColumnSelection
    : COLUMNS LPAREN STRING_LITERAL RPAREN;
topClause: TOP DECIMAL_LITERAL (WITH TIES)?;
fromClause: FROM joinExpr;
arrayJoinClause: (LEFT | INNER)? ARRAY JOIN columnExprList;
windowClause: WINDOW IDENTIFIER AS LPAREN windowExpr RPAREN;
qualifyClause: QUALIFY columnExpr;
prewhereClause: PREWHERE columnExpr;
whereClause: WHERE columnExpr;
groupByClause: GROUP BY (ALL | (CUBE | ROLLUP) LPAREN columnExprList RPAREN | columnExprList) (WITH (CUBE | ROLLUP))? (WITH TOTALS)?;
havingClause: HAVING columnExpr;
orderByClause: ORDER BY (ALL (ASCENDING | DESCENDING | DESC)? (NULLS (FIRST | LAST))? | orderExprList);
limitByClause: LIMIT limitExpr BY columnExprList;
limitClause: LIMIT limitExpr (WITH TIES)?;
settingsClause: SETTINGS settingExprList;

// ==========================================================================
// JOIN — canonical form only
//
// joinOp: strictness always precedes direction. No OUTER keyword.
//   Canonical: (ALL|ANY|SEMI|ANTI|ASOF)? (INNER|LEFT|RIGHT|FULL)
//   Rejected:  LEFT ALL, LEFT OUTER, FULL OUTER ANY
//
// joinOpCross: CROSS JOIN only, no comma join.
//
// joinConstraintClause: USING requires parentheses.
// ==========================================================================
joinExpr
    : joinExpr (GLOBAL | LOCAL)? joinOp? JOIN joinExpr joinConstraintClause  # JoinExprOp
    | joinExpr joinOpCross joinExpr                                          # JoinExprCrossOp
    | tableExpr FINAL? sampleClause?                                         # JoinExprTable
    | LPAREN joinExpr RPAREN                                                 # JoinExprParens
    ;
joinOp
    : (ALL | ANY | ASOF)? INNER                                              # JoinOpInner
    | (SEMI | ALL | ANTI | ANY | ASOF)? (LEFT | RIGHT)                       # JoinOpLeftRight
    | (ALL | ANY)? FULL                                                      # JoinOpFull
    ;
joinOpCross
    : (GLOBAL|LOCAL)? CROSS JOIN
    ;
joinConstraintClause
    : ON columnExprList
    | USING LPAREN columnExprList RPAREN
    ;

sampleClause: SAMPLE ratioExpr (OFFSET ratioExpr)?;
limitExpr: columnExpr ((COMMA | OFFSET) columnExpr)?;
orderExprList: orderExpr (COMMA orderExpr)*;
orderExpr: columnExpr (ASCENDING | DESCENDING | DESC)? (NULLS (FIRST | LAST))? (COLLATE STRING_LITERAL)?;
ratioExpr: numberLiteral (SLASH numberLiteral)?;
settingExprList: settingExpr (COMMA settingExpr)*;
settingExpr: IDENTIFIER EQ_SINGLE settingValue;

settingValue
    : literal                                                              # SettingLiteral
    | LBRACKET RBRACKET                                                    # SettingEmptyArray
    | LBRACKET settingValue (COMMA settingValue)* RBRACKET                 # SettingArray
    | LPAREN settingValue COMMA settingValue (COMMA settingValue)* RPAREN  # SettingTuple
    | IDENTIFIER LPAREN RPAREN                                             # SettingFunctionEmpty
    | IDENTIFIER LPAREN settingValue (COMMA settingValue)* RPAREN          # SettingFunction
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
    : typeName                                                                                       # ColumnTypeExprSimple   // UInt64
    | typeName LPAREN paramSlotName columnTypeExpr (COMMA paramSlotName columnTypeExpr)* RPAREN      # ColumnTypeExprNested   // Nested, named Tuple
    | typeName LPAREN enumValue (COMMA enumValue)* RPAREN                                            # ColumnTypeExprEnum     // Enum
    | typeName LPAREN columnTypeExpr (COMMA columnTypeExpr)* RPAREN                                  # ColumnTypeExprComplex  // Array, Tuple
    | typeName LPAREN columnExprList? RPAREN                                                         # ColumnTypeExprParam    // FixedString(N)
    ;

// typeName admits the lexer keywords that double as ClickHouse type names
// (Array(UInt8), Date, UUID, …). The shared lexer wins these over
// IDENTIFIER, and Grammar1 accepts them through its keyword-tolerant
// identifier rule — Grammar2 must accept them too or canonicalisation
// cannot close G1 type expressions into G2.
typeName: IDENTIFIER | ARRAY | DATE | INTERVAL | TIMESTAMP | UUID;
columnExprList: columnsExpr (COMMA columnsExpr)*;
columnsExpr
    : (tableIdentifier DOT)? ASTERISK  # ColumnsExprAsterisk
    | LPAREN selectUnionStmt RPAREN    # ColumnsExprSubquery
    | columnExpr                       # ColumnsExprColumn
    ;

// ==========================================================================
// columnExpr — CANONICAL FORMS ONLY
//
// All syntactic sugar removed → parsed as ColumnExprFunction.
// CASE removed → caseWithExpression() / caseWithoutExpression().
// Ternary removed → if(cond, then, else).
// == removed from comparison operators.
// ==========================================================================
columnExpr
    : INTERVAL columnExpr interval                                                        # ColumnExprInterval
    | IDENTIFIER (LPAREN columnExprList? RPAREN) OVER LPAREN windowExpr RPAREN            # ColumnExprWinFunction
    | IDENTIFIER (LPAREN columnExprList? RPAREN) OVER IDENTIFIER                          # ColumnExprWinFunctionTarget
    | IDENTIFIER (LPAREN columnExprList? RPAREN)? LPAREN DISTINCT? columnArgList? RPAREN  # ColumnExprFunction
    | literal                                                                             # ColumnExprLiteral
    | paramSlot                                                                           # ColumnExprParamSlot

    | DASH columnExpr                                                                     # ColumnExprNegate
    | columnExpr ( ASTERISK
                 | SLASH
                 | PERCENT
                 ) columnExpr                                                             # ColumnExprPrecedence1
    | columnExpr ( PLUS
                 | DASH
                 | CONCAT
                 ) columnExpr                                                             # ColumnExprPrecedence2
    | columnExpr ( EQ_SINGLE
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
    | columnExpr (alias | AS IDENTIFIER)                                                  # ColumnExprAlias

    | (tableIdentifier DOT)? ASTERISK                                                     # ColumnExprAsterisk
    | LPAREN selectUnionStmt RPAREN                                                       # ColumnExprSubquery
    | LPAREN columnExpr RPAREN                                                            # ColumnExprParens
    | columnIdentifier                                                                    # ColumnExprIdentifier
    | dynamicColumnSelection                                                              # ColumnExprDynamic
    ;
columnArgList: columnArgExpr (COMMA columnArgExpr)*;
columnArgExpr: columnLambdaExpr | columnExpr;
columnLambdaExpr:
    ( LPAREN IDENTIFIER (COMMA IDENTIFIER)* RPAREN
    |        IDENTIFIER (COMMA IDENTIFIER)*
    )
    ARROW columnExpr
    ;
columnIdentifier: (columnQualifier DOT)? nestedIdentifier;
// columnQualifier spells tableIdentifier again on purpose (ADR-0304):
// SLL prediction leaves a rule through every place the rule is invoked, so a
// shared tableIdentifier let `t.c` in a projection be read as `db.table`
// whenever a FROM-clause continuation (`,` `)` WHERE JOIN …) could follow it.
// Only DOT follows columnQualifier, which makes the decision SLL-exact.
columnQualifier: (databaseIdentifier DOT)? (IDENTIFIER | paramSlot);
nestedIdentifier: IDENTIFIER (DOT IDENTIFIER)?;

// Tables

tableExpr
    : tableIdentifier                    # TableExprIdentifier
    | tableFunctionExpr                  # TableExprFunction
    | LPAREN selectUnionStmt RPAREN      # TableExprSubquery
    | tableExpr (alias | AS IDENTIFIER)  # TableExprAlias
    ;
tableFunctionExpr: IDENTIFIER LPAREN tableArgList? RPAREN;
// Mirrors grammar1: a paramSlot is a canonical form in table position, because
// ClickHouse substitutes `{name:Identifier}` there and canonicalization has
// nothing to rewrite it into. ValidateGrammar2 would otherwise reject any
// normalised query parameterised on its database or table.
tableIdentifier: (databaseIdentifier DOT)? (IDENTIFIER | paramSlot);
tableArgList: tableArgExpr (COMMA tableArgExpr)*;
// A bare query as the argument — `view(SELECT …)` — mirrors grammar1; the
// canonical form keeps it as written.
tableArgExpr
    : selectUnionStmt
    | nestedIdentifier
    | tableFunctionExpr
    | literal
    | columnExpr
    ;

// Databases

databaseIdentifier: IDENTIFIER | paramSlot;

// Basics
paramSlot: (LBRACE paramSlotName COLON columnTypeExpr RBRACE);
paramSlotName: IDENTIFIER | interval | keyword;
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

alias: IDENTIFIER;
enumValue: STRING_LITERAL EQ_SINGLE numberLiteral;