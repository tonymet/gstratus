#!/bin/sh
set -eu

# Publish a squashed subtree snapshot of gstratus to the public repository.
# Usage: ./scripts/publish-public.sh [-r remote] [-b branch] [-m message] [-t tag] [--skip-build]

REMOTE="public"
BRANCH="master"
MESSAGE=""
TAG=""
SKIP_BUILD=0

usage() {
    cat >&2 <<'EOF'
Usage: publish-public.sh [OPTIONS]
  -r REMOTE      Git remote name for public repo (default: public)
  -b BRANCH      Target branch on public repo (default: master)
  -m MESSAGE     Commit message (default: "Sync gstratus")
  -t TAG         Optional release tag to create and push (e.g. v0.2.0)
  --skip-build   Skip clean-room 'make test && make build' check during audit
  -h, --help     Show this help
EOF
}

while [ $# -gt 0 ]; do
    case "$1" in
        -r) REMOTE="$2"; shift 2 ;;
        -b) BRANCH="$2"; shift 2 ;;
        -m) MESSAGE="$2"; shift 2 ;;
        -t) TAG="$2"; shift 2 ;;
        --skip-build) SKIP_BUILD=1; shift ;;
        -h|--help) usage; exit 0 ;;
        *) echo "error: unknown option: $1" >&2; usage; exit 2 ;;
    esac
done

SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
PROJ_DIR=$(CDPATH= cd -- "${SCRIPT_DIR}/.." && pwd)
REPO_ROOT=$(git -C "$PROJ_DIR" rev-parse --show-toplevel)
SUBDIR=$(cd "$PROJ_DIR" && git rev-parse --show-prefix | sed 's:/*$::')

if [ -z "$SUBDIR" ]; then
    echo "error: gstratus appears to be at the git root, not a subdirectory" >&2
    exit 1
fi

if ! git -C "$REPO_ROOT" remote get-url "$REMOTE" >/dev/null 2>&1; then
    echo "error: git remote '$REMOTE' not found. Add it first:" >&2
    echo "  git remote add $REMOTE git@github.com:tonymet/gstratus.git" >&2
    exit 1
fi

if [ -z "$MESSAGE" ]; then
    SHORT_HEAD=$(git -C "$REPO_ROOT" rev-parse --short HEAD)
    MESSAGE="Sync gstratus (${SHORT_HEAD})"
fi

PARENT=""
COMMIT=""
TMPDIR=""
cleanup() {
    if [ -n "$TMPDIR" ] && [ -d "$TMPDIR" ]; then
        rm -rf "$TMPDIR"
    fi
}
trap cleanup EXIT INT TERM

# (1) Create a dangling squashed commit from the subdirectory tree at HEAD.
create_commit() {
    echo "==> [1/3] Creating squashed commit-tree from HEAD:${SUBDIR}..."
    git -C "$REPO_ROOT" fetch "$REMOTE" "$BRANCH" >/dev/null 2>&1 || true

    TREE=$(git -C "$REPO_ROOT" rev-parse "HEAD:${SUBDIR}")
    if git -C "$REPO_ROOT" rev-parse --verify "${REMOTE}/${BRANCH}" >/dev/null 2>&1; then
        PARENT=$(git -C "$REPO_ROOT" rev-parse "${REMOTE}/${BRANCH}")
        COMMIT=$(git -C "$REPO_ROOT" commit-tree "$TREE" -p "$PARENT" -m "$MESSAGE")
    else
        echo "    (no existing ${REMOTE}/${BRANCH}; creating initial root commit)"
        COMMIT=$(git -C "$REPO_ROOT" commit-tree "$TREE" -m "$MESSAGE")
    fi
    echo "    Created dangling commit: $COMMIT"
}

# (2) Audit commit metadata, file list, secrets, and clean-room build.
audit_commit() {
    echo ""
    echo "==> [2/3] Auditing commit $COMMIT..."
    git -C "$REPO_ROOT" cat-file -p "$COMMIT"
    echo ""
    echo "--- Reachable history (max 5) ---"
    git -C "$REPO_ROOT" log --oneline "$COMMIT" -n 5

    echo ""
    if [ -n "$PARENT" ]; then
        echo "--- Diff stat vs ${REMOTE}/${BRANCH} ---"
        git -C "$REPO_ROOT" diff --stat "$PARENT" "$COMMIT"
    else
        echo "--- Tracked files in snapshot ---"
        git -C "$REPO_ROOT" ls-tree -r --long "$COMMIT"
    fi

    TMPDIR=$(mktemp -d)
    git -C "$REPO_ROOT" archive "$COMMIT" | tar -x -C "$TMPDIR"

    echo ""
    if command -v gitleaks >/dev/null 2>&1; then
        echo "--- Running gitleaks ---"
        gitleaks detect --no-git --source "$TMPDIR" --verbose
    else
        echo "warning: gitleaks not found; skipping secret scan" >&2
    fi

    if [ "$SKIP_BUILD" -eq 0 ]; then
        echo ""
        echo "--- Running clean-room 'make test && make build' ---"
        (cd "$TMPDIR" && make test && make build)
    fi
}

# (3) Push the audited commit (and optional tag) after interactive confirmation.
push_commit() {
    echo ""
    echo "==> [3/3] Ready to push to ${REMOTE}/${BRANCH}:"
    echo "    Commit: $COMMIT"
    if [ -n "$TAG" ]; then
        echo "    Tag:    $TAG"
    fi
    printf "Proceed with push? [y/N] "
    read -r ANS
    case "$ANS" in
        y|Y|yes|YES)
            git -C "$REPO_ROOT" push "$REMOTE" "${COMMIT}:refs/heads/${BRANCH}"
            if [ -n "$TAG" ]; then
                git -C "$REPO_ROOT" push "$REMOTE" "${COMMIT}:refs/tags/${TAG}"
            fi
            echo "Published $COMMIT to ${REMOTE}/${BRANCH}."
            ;;
        *)
            echo "Aborted. Commit $COMMIT was not pushed (still dangling)."
            exit 1
            ;;
    esac
}

create_commit
audit_commit
push_commit
