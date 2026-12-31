#!/usr/bin/env bash
# Ratchet for gate thresholds against the merge-base of HEAD and the given
# ref: coverage minimums may only grow, the gocognit limit may only drop, and
# configs that would shadow the gated files fail.
# Fail-closed: a git error, a disallowed byte or a missing, duplicate or
# non-numeric definition exits 1. Must run under bash 3.2 (macOS) and any
# POSIX awk (mawk, gawk, BSD).
set -uo pipefail

if [ "$#" -ne 1 ] || [ -z "$1" ]; then
  echo "использование: scripts/thresholds-check.sh <ref базы>" >&2
  exit 2
fi
gates_base="$1"

cd "$(git rev-parse --show-toplevel)" || exit 1

die() {
  echo "$*" >&2
  exit 1
}

# Each parser prints the value and exits 0, or prints the reason and exits 3
# when the metric is not defined, or 1 when its definition is invalid.

# Make drops the CR of a CRLF line end and then joins backslash-continued
# lines before it parses them, so a line continuing the previous one is not
# at the start of a line.
IFS= read -r -d '' makefile_awk <<'AWK'
function has_token(s, k) {
  return (s ~ ("(^|[^A-Za-z0-9_])" k "([^A-Za-z0-9_]|$)"))
}
function check(line, rest) {
  if (!has_token(line, key))
    return
  if (key == "MUTATION_MODE" && line ~ /^MUTATION_MODE := (warn|block)$/) {
    count++
    value = (line == "MUTATION_MODE := block" ? 1 : 0)
    return
  }
  if (key ~ /_MUTATION_MIN$/ && line ~ ("^" key " := ([789][0-9]|100)$")) {
    count++
    value = substr(line, length(key) + 5)
    return
  }
  if (key !~ /_MUTATION_MIN$|^MUTATION_MODE$/ && line ~ ("^" key " := [0-9]+(\\.[0-9]+)?$")) {
    count++
    value = substr(line, length(key) + 5)
    return
  }
  rest = line
  gsub("[$][(]" key "[)]", "", rest)
  gsub("[$][{]" key "[}]", "", rest)
  if (has_token(rest, key))
    bad = bad (bad == "" ? "" : ",") start
}
{
  sub(/\r$/, "")
  if (pending) {
    logical = logical "\n" $0
  } else {
    logical = $0
    start = NR
  }
  pending = (logical ~ /\\$/)
  if (!pending)
    check(logical)
}
END {
  if (pending)
    check(logical)
  if (bad != "") {
    print "Makefile:" bad ": " key " допускается только в одном присваивании «" key " := <число>» в начале строки и в ссылках $(" key ") / ${" key "}"
    exit 1
  }
  if (count > 1) {
    print "в Makefile несколько присваиваний «" key " := <число>» (найдено: " count "), допускается одно"
    exit 1
  }
  if (count == 0) {
    print "в Makefile нет присваивания «" key " := <число>»"
    exit 3
  }
  print value
}
AWK

# BEGIN:frontend
# The key search runs on the text with comments and string contents removed,
# keeping only a quoted key name 'thresholds' / "thresholds". As in JS, a #!
# first line is a comment. Escapes, regex literals and ${…} substitutions are
# not tokenized, so any backslash (a Unicode escape could spell the key), a
# bare / outside strings and comments, a substitution or an unterminated
# string or comment fails.
IFS= read -r -d '' vite_awk <<'AWK'
{
  text = text "\n" $0
}
END {
  if (index(text, "\\") > 0) {
    print "в frontend/vite.config.ts символ \\: проверка порогов не разбирает экранирование"
    exit 1
  }
  code = ""
  state = "code"
  start = 1
  if (substr(text, 2, 2) == "#!") {
    code = "\n"
    state = "line"
    start = 2
  }
  n = length(text)
  for (i = start; i <= n; i++) {
    c = substr(text, i, 1)
    if (state == "line") {
      if (c == "\n") {
        code = code c
        state = "code"
      }
      continue
    }
    if (state == "block") {
      if (c == "*" && substr(text, i + 1, 1) == "/") {
        code = code " "
        state = "code"
        i++
      }
      continue
    }
    if (state == "quote") {
      if (c == quote) {
        code = code quote (literal == "thresholds" && quote != "`" ? literal : "") quote
        state = "code"
      } else if (quote != "`" && c == "\n") {
        print "в frontend/vite.config.ts незакрытая строка"
        exit 1
      } else if (quote == "`" && c == "$" && substr(text, i + 1, 1) == "{") {
        print "в frontend/vite.config.ts подстановка ${…} в шаблонной строке: проверка порогов её не разбирает"
        exit 1
      } else {
        literal = literal c
      }
      continue
    }
    if (c == "/") {
      d = substr(text, i + 1, 1)
      if (d == "/") {
        state = "line"
      } else if (d == "*") {
        state = "block"
      } else {
        print "в frontend/vite.config.ts символ / вне строки и комментария (деление или регулярное выражение): проверка порогов его не разбирает"
        exit 1
      }
      i++
      continue
    }
    if (c == "'" || c == "\"" || c == "`") {
      quote = c
      literal = ""
      state = "quote"
      continue
    }
    code = code c
  }
  if (state == "quote") {
    print "в frontend/vite.config.ts незакрытая строка"
    exit 1
  }
  if (state == "block") {
    print "в frontend/vite.config.ts незакрытый комментарий /* … */"
    exit 1
  }
  if (match(code, /\][[:space:]]*:/)) {
    print "в frontend/vite.config.ts вычисляемый ключ свойства […]:; проверка порогов его не разбирает"
    exit 1
  }
  rest = code
  while (match(rest, /[^A-Za-z0-9_$]['"]?thresholds['"]?[[:space:]]*:/)) {
    count++
    rest = substr(rest, RSTART + RLENGTH)
    if (count == 1)
      object = rest
  }
  if (count == 0) {
    print "в frontend/vite.config.ts нет ключа thresholds"
    exit 3
  }
  if (count > 1) {
    print "в frontend/vite.config.ts несколько ключей thresholds (найдено: " count "), допускается один"
    exit 1
  }
  sub(/^[[:space:]]+/, "", object)
  close_at = index(object, "}")
  if (substr(object, 1, 1) != "{" || close_at == 0) {
    print "thresholds в frontend/vite.config.ts должен быть объектом-литералом { … }"
    exit 1
  }
  body = substr(object, 2, close_at - 2)
  if (index(body, "{") > 0) {
    print "в thresholds в frontend/vite.config.ts вложенный объект; допускаются только ключи lines, statements, functions, branches с числами"
    exit 1
  }
  # BSD awk's split() also breaks at newlines whatever the separator.
  gsub(/\n/, " ", body)
  n = split(body, entries, ",")
  for (i = 1; i <= n; i++) {
    entry = entries[i]
    sub(/^[[:space:]]+/, "", entry)
    sub(/[[:space:]]+$/, "", entry)
    if (entry == "" && i == n)
      continue
    if (entry !~ /^(lines|statements|functions|branches)[[:space:]]*:[[:space:]]*[0-9]+(\.[0-9]+)?$/) {
      print "недопустимый элемент thresholds в frontend/vite.config.ts: «" entry "»; допускаются только ключи lines, statements, functions, branches с числами"
      exit 1
    }
    name = entry
    sub(/[[:space:]]*:.*$/, "", name)
    if (name in values) {
      print "ключ " name " в thresholds в frontend/vite.config.ts повторяется"
      exit 1
    }
    values[name] = entry
    sub(/^[^:]*:[[:space:]]*/, "", values[name])
  }
  if (!(key in values)) {
    print "в thresholds в frontend/vite.config.ts нет ключа " key
    exit 3
  }
  print values[key]
}
AWK
# END:frontend

IFS= read -r -d '' golangci_awk <<'AWK'
/^[[:space:]]*(#.*)?$/ {
  next
}
{
  stripped = $0
  sub(/^ +/, "", stripped)
  indent = length($0) - length(stripped)
  if (indent == 0) {
    in_linters = (stripped ~ /^linters:[[:space:]]*(#.*)?$/)
    in_enable = 0
    linters_child_indent = -1
  } else {
    if (in_linters && linters_child_indent < 0)
      linters_child_indent = indent
    if (in_enable && (indent < enable_depth || (indent == enable_depth && stripped !~ /^-[[:space:]]/ && stripped != "-")))
      in_enable = 0
    if (in_linters && indent == linters_child_indent && stripped ~ /^enable:[[:space:]]*(#.*)?$/) {
      in_enable = 1
      enable_depth = indent
    }
    if (in_enable && stripped ~ /^- gocognit[[:space:]]*(#.*)?$/)
      enabled = 1
  }
  if (inside && indent <= depth)
    inside = 0
  if (stripped ~ /^gocognit:[[:space:]]*(#.*)?$/) {
    inside = 1
    depth = indent
    next
  }
  if (!inside || stripped !~ /^min-complexity:/)
    next
  count++
  if (stripped !~ /^min-complexity:[[:space:]]*[0-9]+(\.[0-9]+)?[[:space:]]*(#.*)?$/) {
    bad = bad (bad == "" ? "" : ",") NR
    next
  }
  value = stripped
  sub(/^min-complexity:[[:space:]]*/, "", value)
  sub(/[[:space:]]*(#.*)?$/, "", value)
}
END {
  if (bad != "") {
    print ".golangci.yml:" bad ": min-complexity под gocognit: должен быть числом"
    exit 1
  }
  if (!enabled) {
    print "в .golangci.yml gocognit не включён в linters.enable"
    exit 1
  }
  if (count > 1) {
    print "в .golangci.yml несколько ключей min-complexity под gocognit: (найдено: " count "), допускается один"
    exit 1
  }
  if (count == 0) {
    print "в .golangci.yml нет min-complexity под gocognit:"
    exit 3
  }
  print value
}
AWK

# Bash command substitution silently drops NUL bytes, which make still sees;
# YAML also breaks lines at CR, NEL, U+2028 and U+2029; a JS key may start
# with an invisible identifier character. So the raw bytes of every parsed
# file are checked before its text is read into a variable, with LC_ALL=C to
# keep tr and awk byte-oriented. CR is allowed only right before LF.
#   ascii: printable ASCII, TAB and LF only;
#   text:  no other C0 control and no DEL;
#   yaml:  as text, and no C1 control, U+2028, U+2029, or U+FEFF after the
#          start of the file.
IFS= read -r -d '' charset_awk <<'AWK'
{
  line = $0
  sub(/\r$/, "", line)
  if (charset == "ascii")
    flagged = (line ~ /[^\011\040-\176]/)
  else
    flagged = (line ~ /[\001-\010\013-\037\177]/)
  if (!flagged && charset == "yaml") {
    if (NR == 1 && substr(line, 1, 3) == "\357\273\277")
      line = substr(line, 4)
    flagged = (line ~ /\302[\200-\237]/ || index(line, "\342\200\250") > 0 || index(line, "\342\200\251") > 0 || index(line, "\357\273\277") > 0)
  }
  if (flagged)
    bad = bad (bad == "" ? "" : ",") NR
}
END {
  if (nul + 0 > 0) {
    print file ": недопустимый байт NUL (найдено: " nul + 0 ")"
    exit 1
  }
  if (last_cr + 0 > 0 && !flagged)
    bad = bad (bad == "" ? "" : ",") NR
  if (bad == "")
    exit 0
  if (charset == "ascii")
    print file ":" bad ": недопустимый символ: допускаются только печатные символы ASCII, табуляция и перевод строки, CR — только перед LF"
  else if (charset == "yaml")
    print file ":" bad ": недопустимый символ: управляющий (кроме табуляции и перевода строки, в том числе C1 и NEL), DEL, CR не перед LF, U+2028, U+2029 или U+FEFF не в начале файла"
  else
    print file ":" bad ": недопустимый символ: управляющий (кроме табуляции и перевода строки), DEL или CR не перед LF"
  exit 1
}
AWK

base="$(git merge-base HEAD "$gates_base" 2>/dev/null)" || die "не найдена база для проверки порогов: нет ref $gates_base или его общего предка с HEAD; выполните git fetch origin main или задайте GATES_BASE"
echo "пороги против $gates_base (merge-base $base)"

status=0

show_base() {
  git show "$base:$file"
}

read_current() {
  cat -- "$file" 2>/dev/null
}

# guard <charset> <reader>: exits 0 when the bytes the reader prints are
# allowed, 1 with the reason printed, or 2 when the reader fails.
guard() {
  local charset="$1" reader="$2" nul last_cr read_rc check_rc
  nul="$("$reader" | LC_ALL=C tr -dc '\000' | wc -c)" || return 2
  last_cr="$("$reader" | tail -c 1 | LC_ALL=C tr -dc '\015' | wc -c)" || return 2
  "$reader" | LC_ALL=C awk -v file="$file" -v charset="$charset" -v nul="$nul" -v last_cr="$last_cr" "$charset_awk"
  read_rc=${PIPESTATUS[0]} check_rc=${PIPESTATUS[1]}
  [ "$read_rc" = 0 ] || return 2
  [ "$check_rc" = 0 ] || return 1
}

# load <file> <charset>
load() {
  local listed charset="$2"
  file="$1"
  base_present=0
  base_text=""
  base_guard_rc=0
  base_guard_msg=""
  listed="$(git ls-tree --name-only "$base" -- "$file")" || die "git ls-tree не смог проверить $file в базе $base"
  if [ -n "$listed" ]; then
    [ "$listed" = "$file" ] || die "git ls-tree вернул для $file в базе $base неожиданный путь: $listed"
    base_guard_msg="$(guard "$charset" show_base)"
    base_guard_rc=$?
    [ "$base_guard_rc" -le 1 ] || die "git show не смог прочитать $file в базе $base"
    if [ "$base_guard_rc" = 0 ]; then
      base_text="$(show_base)" || die "git show не смог прочитать $file в базе $base"
    fi
    base_present=1
  fi
  current_present=0
  current_text=""
  current_guard_msg="$(guard "$charset" read_current)"
  current_guard_rc=$?
  if [ "$current_guard_rc" = 0 ]; then
    current_text="$(read_current)" && current_present=1
  elif [ "$current_guard_rc" = 1 ]; then
    current_present=1
  fi
}

# check <metric> <awk program> <key> <up|down> [initial floor]
check() {
  local metric="$1" program="$2" key="$3" direction="$4"
  local base_value base_rc current_value current_rc base_shown current_shown verdict ok

  if [ "$base_present" = 1 ] && [ "$base_guard_rc" = 1 ]; then
    base_value="$base_guard_msg"
    base_rc=1
  elif [ "$base_present" = 1 ]; then
    base_value="$(printf '%s\n' "$base_text" | awk -v key="$key" "$program")"
    base_rc=$?
  else
    base_value=""
    base_rc=3
  fi
  if [ "$current_present" = 1 ] && [ "$current_guard_rc" = 1 ]; then
    current_value="$current_guard_msg"
    current_rc=1
  elif [ "$current_present" = 1 ]; then
    current_value="$(printf '%s\n' "$current_text" | awk -v key="$key" "$program")"
    current_rc=$?
  else
    current_value="нет файла $file"
    current_rc=1
  fi

  if [ "$base_rc" = 3 ] && [ -n "${5:-}" ]; then
    base_value="$5"
    base_rc=0
  fi
  base_shown="$base_value"
  current_shown="$current_value"
  ok=0
  case "$base_rc" in
    0) ;;
    3) base_shown="нет" ;;
    *) base_shown="ошибка" ;;
  esac
  [ "$current_rc" = 0 ] || current_shown="ошибка"

  if [ "$base_rc" != 0 ] && [ "$base_rc" != 3 ]; then
    verdict="ошибка в базе $base: $base_value"
    if [ "$current_rc" != 0 ]; then
      verdict="$verdict; ошибка в рабочем дереве: $current_value"
    fi
  elif [ "$current_rc" != 0 ]; then
    verdict="ошибка в рабочем дереве: $current_value"
  elif [ "$base_rc" = 3 ]; then
    verdict="новая метрика, в базе её нет: не сравнивается"
    ok=1
  elif [ "$direction" = up ]; then
    if awk -v b="$base_value" -v c="$current_value" 'BEGIN { exit !(c + 0 >= b + 0) }'; then
      verdict="OK"
      ok=1
    else
      verdict="порог снизился, а он может только расти"
    fi
  else
    if awk -v b="$base_value" -v c="$current_value" 'BEGIN { exit !(c + 0 <= b + 0) }'; then
      verdict="OK"
      ok=1
    else
      verdict="порог вырос, а он может только снижаться"
    fi
  fi

  if [ "$ok" = 1 ]; then
    echo "$metric: $base_shown → $current_shown — $verdict"
  else
    echo "$metric: $base_shown → $current_shown — $verdict" >&2
    status=1
  fi
}

# Keep the coverage recipe and failure handling fixed, independently of
# the numeric ratchet. Join continuations before checking target definitions.
coverage_rules() {
  LC_ALL=C awk '
    {
      sub(/\r$/, "")
      line = line $0
      if (sub(/\\$/, " ", line))
        next
      # A phony target with an inactive recipe succeeds without running Go.
      # Do not evaluate Make expressions from the working tree.
      if (line ~ /^[[:space:]]*(override[[:space:]]+|export[[:space:]]+|private[[:space:]]+)*define[[:space:]]+/)
        definitions++
      else if (line ~ /^[ ]*endef([[:space:]#]|$)/ && definitions)
        definitions--
      else if (!definitions && line ~ /^[[:space:]]*(ifeq|ifneq|ifdef|ifndef)([[:space:]#]|$)/)
        conditions++
      else if (!definitions && line ~ /^[[:space:]]*endif([[:space:]#]|$)/ && conditions)
        conditions--
      if (line !~ /^[[:space:]]*(#|$)/) {
        if (line !~ /^\t/)
          recipe = (line ~ /(^|[[:space:]])go-cover[[:space:]]*:/)
        protected = (recipe || line ~ /go-cover|COVER_PKGS|TEST_ENV|TEST_DATABASE_URL|TEST_NATS_URL|GO_TEST_SHUFFLE|\.IGNORE|MAKEFLAGS|GNUMAKEFLAGS|GOFLAGS|SHELL|\.RECIPEPREFIX/)
        if ((protected || line ~ /^([A-Z]+_MUTATION_MIN|MUTATION_MODE) := / || line ~ /^((GO|FRONTEND|MOBILE)_DIFF_)?COVER_MIN := /) && (conditions || definitions))
          exit 1
        if (protected)
          print line
      }
      line = ""
    }
    END { if (line != "") print line }
  '
}

check_coverage_policy() {
  local policy=scripts/go-cover.sh listed before after
  listed="$(git ls-tree --name-only "$base" -- "$policy")" || die "не удалось проверить $policy в базе"
  [ -n "$listed" ] || return 0
  if [ -L "$policy" ] || ! git show "$base:$policy" | cmp -s - "$policy"; then
    die "нельзя менять политику покрытия Go в $policy"
  fi
  before="$(printf '%s\n' "$base_text" | coverage_rules)" || die "не удалось проверить базовый Makefile"
  after="$(printf '%s\n' "$current_text" | coverage_rules)" || die "правила покрытия Go должны быть вне условных блоков и define в Makefile"
  [ "$before" = "$after" ] || die "нельзя менять вызов go-cover или игнорировать ошибки покрытия в Makefile"
}

load Makefile text
check go "$makefile_awk" "COVER_MIN" up
check_coverage_policy
check MUTATION_MODE "$makefile_awk" MUTATION_MODE up 0
check GO_MUTATION_MIN "$makefile_awk" GO_MUTATION_MIN up 70
check GO_DIFF_COVER_MIN "$makefile_awk" GO_DIFF_COVER_MIN up 95
# BEGIN:frontend
check FRONTEND_MUTATION_MIN "$makefile_awk" FRONTEND_MUTATION_MIN up 70
check FRONTEND_DIFF_COVER_MIN "$makefile_awk" FRONTEND_DIFF_COVER_MIN up 95
# END:frontend
# BEGIN:mobile
check MOBILE_DIFF_COVER_MIN "$makefile_awk" MOBILE_DIFF_COVER_MIN up 95
check mobile "$makefile_awk" "MOBILE_COVERAGE_MIN" up
# END:mobile

# BEGIN:frontend
load frontend/vite.config.ts ascii
for key in lines statements functions branches; do
  check "frontend $key" "$vite_awk" "$key" up
done
# END:frontend

load .golangci.yml yaml
check gocognit "$golangci_awk" "" down

# Candidates come only from git: a filesystem scan would also find ignored
# worktrees under .claude/worktrees/, and on a case-insensitive filesystem
# "makefile" would resolve to Makefile. A path with a newline splits into
# fragments, which can only add matches.
files="$(git ls-files --cached --others --exclude-standard -z | tr '\0' '\n')" || die "git ls-files завершился с ошибкой: теневые конфиги не проверены"
while IFS= read -r f; do
  case "$f" in
    GNUmakefile | makefile) gated=Makefile ;;
# BEGIN:frontend
    frontend/vitest.config.* | frontend/vitest.workspace.*) gated=frontend/vite.config.ts ;;
    frontend/vite.config.ts) continue ;;
    frontend/vite.config.*) gated=frontend/vite.config.ts ;;
    frontend/eslint.config.js) continue ;;
    frontend/eslint.config.* | frontend/*/eslint.config.*) gated=frontend/eslint.config.js ;;
# END:frontend
# BEGIN:mobile
    mobile/analysis_options.yaml) continue ;;
    analysis_options.yaml | */analysis_options.yaml) gated=mobile/analysis_options.yaml ;;
# END:mobile
    .golangci.yml) continue ;;
    .golangci.* | */.golangci.*) gated=.golangci.yml ;;
    .github/zizmor.yml) continue ;;
    zizmor.yml | zizmor.yaml | */zizmor.yml | */zizmor.yaml) gated=.github/zizmor.yml ;;
# BEGIN:frontend
    frontend/.prettierrc.json) continue ;;
    .prettierrc | .prettierrc.* | */.prettierrc | */.prettierrc.* | prettier.config.* | */prettier.config.*) gated=frontend/.prettierrc.json ;;
# END:frontend
    *) continue ;;
  esac
  echo "теневой конфиг $f: инструмент прочитает его вместо $gated или вместе с ним; удалите его" >&2
  status=1
done <<<"$files"

exit "$status"
