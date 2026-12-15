#!/usr/bin/env bash
# `make up` calls this with no arguments from the repository root; `make tunnel`
# calls it with --tunnel after its token check and guard. It loads the four
# optional deployment inputs from the private .env.deploy file (the caller's
# environment wins), refuses to rebuild if the running stack holds a setting
# this deployment would empty, then rebuilds and (for `make up`) resumes a
# stopped tunnel. Values are never printed or passed as Docker arguments.

set -euo pipefail

compose_file=deploy/docker-compose.yml
config=.env.deploy

# The make target being run, used in messages and to pick the tunnel profile.
target=up
compose=(docker compose -f "$compose_file")
case ${1-} in
'') ;;
--tunnel)
	target=tunnel
	compose+=(--profile tunnel)
	;;
*)
	echo "up: unknown argument: $1" >&2
	exit 1
	;;
esac

# Deployment input names, and the matching names inside the backpack container.
# Telegram has its own container names; the other two are the same on both sides.
names=(BACKPACK_GITHUB_SECRET TELEGRAM_BOT_TOKEN TELEGRAM_USER_ID BACKPACK_PUBLIC_URL)
container_names=(BACKPACK_GITHUB_SECRET BACKPACK_TELEGRAM_BOT_TOKEN BACKPACK_TELEGRAM_USER_ID BACKPACK_PUBLIC_URL)

declare -A file_values=()

if [[ -e $config || -L $config ]]; then
	if [[ -L $config ]]; then
		echo "up: .env.deploy is a symlink; replace it with a private regular file at the repository root: (umask 077 && touch .env.deploy && chmod 600 .env.deploy)." >&2
		exit 1
	fi
	if [[ ! -f $config || ! -r $config || ! -O $config ]]; then
		echo "up: .env.deploy must be a readable regular file owned by you." >&2
		exit 1
	fi
	mode=$(stat -c '%a' -- "$config")
	if (( (8#$mode & 077) != 0 )); then
		echo "up: .env.deploy must have no group or other permission bits (chmod 600 .env.deploy)." >&2
		exit 1
	fi
	# Read as data: no sourcing, no evaluation, and nothing decoded or trimmed.
	while IFS= read -r line || [[ -n $line ]]; do
		[[ -z $line || $line == \#* ]] && continue
		[[ $line == *=* ]] || continue
		key=${line%%=*}
		value=${line#*=}
		case $key in
		BACKPACK_GITHUB_SECRET | TELEGRAM_BOT_TOKEN | TELEGRAM_USER_ID | BACKPACK_PUBLIC_URL)
			file_values[$key]=$value
			;;
		esac
	done < "$config"
fi

# A defined caller variable wins over the file, even when it is empty.
declare -A want=()
for name in "${names[@]}"; do
	if [[ -v $name ]]; then
		want[$name]=${!name}
	elif [[ -n ${file_values[$name]+set} ]]; then
		want[$name]=${file_values[$name]}
	else
		want[$name]=
	fi
done

export BACKPACK_GITHUB_SECRET="${want[BACKPACK_GITHUB_SECRET]}"
export TELEGRAM_BOT_TOKEN="${want[TELEGRAM_BOT_TOKEN]}"
export TELEGRAM_USER_ID="${want[TELEGRAM_USER_ID]}"
export BACKPACK_PUBLIC_URL="${want[BACKPACK_PUBLIC_URL]}"

check_failed() {
	echo "$target: could not check running Backpack settings on the selected Docker context; refusing to rebuild." >&2
	echo "  Check that the selected Docker host is reachable, then run make $target again." >&2
	exit 1
}

if ! container=$("${compose[@]}" ps --status running -q backpack 2>/dev/null); then
	check_failed
fi

if [[ -n $container ]]; then
	# Several ids would be unusual; the service has just one running container.
	container=${container%%$'\n'*}
	if ! running=$(docker inspect --format '{{range .Config.Env}}{{println (printf "%q" .)}}{{end}}' "$container" 2>/dev/null); then
		check_failed
	fi

	declare -A running_set=()
	while IFS= read -r entry || [[ -n $entry ]]; do
		[[ -z $entry ]] && continue
		# Each entry is quoted by the inspect format, e.g. "NAME=value".
		if [[ $entry == \"*\" ]]; then
			entry=${entry#\"}
			entry=${entry%\"}
		fi
		for cname in "${container_names[@]}"; do
			if [[ $entry == "$cname="* && -n ${entry#"$cname="} ]]; then
				running_set[$cname]=1
			fi
		done
	done <<< "$running"

	missing=()
	for i in "${!names[@]}"; do
		name=${names[$i]}
		cname=${container_names[$i]}
		if [[ -n ${running_set[$cname]+set} && -z ${want[$name]} ]]; then
			missing+=("$name")
		fi
	done
	if (( ${#missing[@]} > 0 )); then
		echo "$target: refusing to rebuild: the running Backpack stack has settings this deployment would empty." >&2
		for name in "${missing[@]}"; do
			echo "  missing: $name" >&2
		done
		echo "  Supply them in the caller's environment or in .env.deploy (chmod 600) at the repository root." >&2
		exit 1
	fi
fi

"${compose[@]}" up -d --build
# `make tunnel` started the tunnel itself; `make up` resumes a stopped one.
[[ $target == tunnel ]] || "$(dirname "$0")/tunnel-resume.sh"
