#!/bin/sh
# Extract structured release notes for a given version/tag from CHANGELOG.md,
# falling back to grouped Conventional Commits from git history if missing.
#
# Usage: ./scripts/release-notes.sh <tag-or-version> [changelog-path]

set -eu

if [ "$#" -lt 1 ] || [ -z "$1" ]; then
  echo "usage: $0 <tag-or-version> [changelog-path]" >&2
  exit 1
fi

RAW_VER="$1"
VER="${RAW_VER#v}"
VER="${VER#V}"

SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
REPO_ROOT="${RELEASE_NOTES_REPO_ROOT:-$(CDPATH= cd -- "${SCRIPT_DIR}/.." && pwd)}"
CHANGELOG_FILE="${2:-${REPO_ROOT}/CHANGELOG.md}"

extract_from_changelog() {
  [ -f "$CHANGELOG_FILE" ] || return 1
  awk -v target="$VER" '
    function parse_ver_heading(line,    lvl, rest, tok) {
      if (line ~ /^#[[:space:]]+/) {
        lvl = 1
        rest = substr(line, 2)
      } else if (line ~ /^##[[:space:]]+/) {
        lvl = 2
        rest = substr(line, 3)
      } else {
        return ""
      }
      sub(/^[[:space:]]+/, "", rest)
      tok = rest
      sub(/[[:space:]()].*$/, "", tok)
      if (substr(tok, 1, 1) == "[" && substr(tok, length(tok), 1) == "]") {
        tok = substr(tok, 2, length(tok) - 2)
      }
      if (substr(tok, 1, 1) == "v" || substr(tok, 1, 1) == "V") {
        tok = substr(tok, 2)
      }
      if (tok ~ /^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$/) {
        return lvl ":" tok
      }
      return ""
    }

    {
      sub(/\r$/, "", $0)
      vh = parse_ver_heading($0)
      if (!found) {
        if (vh != "") {
          colon = index(vh, ":")
          lvl = substr(vh, 1, colon - 1) + 0
          ver = substr(vh, colon + 1)
          if (ver == target) {
            found = 1
            found_lvl = lvl
            next
          }
        }
        next
      }

      if (vh != "") {
        exit
      }
      if (found_lvl == 2 && $0 ~ /^#[[:space:]]+/) {
        exit
      }

      lines[++n] = $0
    }

    END {
      if (!found) exit 1
      start = 1
      while (start <= n && lines[start] ~ /^[[:space:]]*$/) start++
      end = n
      while (end >= start && lines[end] ~ /^[[:space:]]*$/) end--
      if (start > end) exit 1

      has_h2 = 0
      has_h3 = 0
      for (i = start; i <= end; i++) {
        if (lines[i] ~ /^##[[:space:]]+/) has_h2 = 1
        if (lines[i] ~ /^###[[:space:]]+/) has_h3 = 1
      }
      shift_h = (!has_h2 && has_h3) ? 1 : 0

      for (i = start; i <= end; i++) {
        line = lines[i]
        if (shift_h && line ~ /^###+[[:space:]]+/) {
          line = substr(line, 2)
        }
        print line
      }
    }
  ' "$CHANGELOG_FILE"
}

fallback_from_git() {
  if git -C "$REPO_ROOT" rev-parse -q --verify "refs/tags/v${VER}" >/dev/null 2>&1; then
    END_REF="v${VER}"
  elif git -C "$REPO_ROOT" rev-parse -q --verify "refs/tags/${RAW_VER}" >/dev/null 2>&1; then
    END_REF="${RAW_VER}"
  else
    END_REF="HEAD"
  fi

  PREV_TAG=$(git -C "$REPO_ROOT" describe --tags --abbrev=0 --match "v[0-9]*" "${END_REF}^" 2>/dev/null || true)
  if [ -n "$PREV_TAG" ]; then
    RANGE="${PREV_TAG}..${END_REF}"
  else
    RANGE="${END_REF}"
  fi

  git -C "$REPO_ROOT" log "$RANGE" --no-merges --pretty=format:"%s" | awk '
    function map_area(scope,    s) {
      s = scope
      sub(/,.*$/, "", s)
      if (s == "tunnel" || s == "ikev2" || s == "anyconnect") return "隧道"
      if (s == "routing" || s == "netif") return "路由"
      if (s == "proxy" || s == "proxy-config" || s == "sysproxy") return "代理"
      if (s == "rules") return "规则"
      if (s == "gui" || s == "ui") return "界面"
      if (s == "tray") return "托盘"
      if (s == "update") return "更新"
      if (s == "config" || s == "appdir" || s == "applog" || s == "uninstall" || s == "autostart") return "设置"
      return ""
    }

    BEGIN {
      kind_names[1] = "新功能"
      kind_names[2] = "改进"
      kind_names[3] = "性能改进"
      kind_names[4] = "错误修复"
    }

    {
      line = $0
      sub(/^[[:space:]]+/, "", line)
      if (line == "") next

      ctype = ""
      cscope = ""
      msg = line
      if (match(line, /^[a-z]+(\([^)]+\))?!?:[[:space:]]+/)) {
        prefix = substr(line, 1, RLENGTH)
        msg = substr(line, RLENGTH + 1)
        ctype = prefix
        sub(/(\([^)]+\))?!?:[[:space:]]+$/, "", ctype)
        if (index(prefix, "(") > 0) {
          cscope = prefix
          sub(/^[a-z]+\(/, "", cscope)
          sub(/\).*$/, "", cscope)
        }
      }

      if (ctype == "docs" || ctype == "test" || ctype == "ci" || ctype == "style") next
      if (ctype == "chore" && (cscope == "release" || msg ~ /^bump version/)) next

      if (ctype == "feat") k = 1
      else if (ctype == "perf") k = 3
      else if (ctype == "fix") k = 4
      else k = 2

      area = map_area(cscope)
      key = k SUBSEP area
      if (!(key in seen_area)) {
        seen_area[key] = 1
        area_order[k, ++area_cnt[k]] = area
      }
      items[key, ++item_cnt[key]] = msg
      total_k[k]++
      total++
    }

    END {
      if (total == 0) exit 1
      first_sec = 1
      for (k = 1; k <= 4; k++) {
        if (!total_k[k]) continue
        if (!first_sec) print ""
        first_sec = 0
        print "## " kind_names[k]
        if ((k SUBSEP "") in item_cnt) {
          print ""
          key = k SUBSEP ""
          for (j = 1; j <= item_cnt[key]; j++) {
            print "- " items[key, j]
          }
        }
        for (a = 1; a <= area_cnt[k]; a++) {
          area = area_order[k, a]
          if (area == "") continue
          print ""
          print "### " area
          key = k SUBSEP area
          for (j = 1; j <= item_cnt[key]; j++) {
            print "- " items[key, j]
          }
        }
      }
    }
  '
}

if NOTES=$(extract_from_changelog); then
  printf '%s\n' "$NOTES"
  exit 0
fi

if NOTES=$(fallback_from_git); then
  printf '%s\n' "$NOTES"
  exit 0
fi

exit 1
