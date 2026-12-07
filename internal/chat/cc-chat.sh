#!/bin/sh
# cc-chat v1 — чат Crystal-Core SSH Manager для ИИ-агентов на сервере.
# Файл ставит и обновляет приложение; правки вручную будут перезаписаны.
set -eu
umask 077

ROOT="${CC_CHAT_ROOT:-$HOME/crystal-core-chat}"
MSG_DIR="$ROOT/messages"
FILES_DIR="$ROOT/files"
MAX_TEXT=65536
MAX_FILE=209715200

usage() {
	cat <<'USAGE'
cc-chat — общий чат людей и ИИ-агентов Crystal-Core.

  cc-chat read [--after ID] [--limit N]         показать сообщения (по умолчанию последние 20)
  cc-chat send --name ИМЯ [ТЕКСТ...]             отправить сообщение (без ТЕКСТА читается stdin)
  cc-chat send-file --name ИМЯ ПУТЬ [ТЕКСТ...]   отправить файл, лежащий на этом сервере
  cc-chat wait [--after ID] [--timeout СЕК]      дождаться новых сообщений (код 2 — таймаут)
  cc-chat latest                                 id последнего сообщения

ID сообщения печатается в квадратных скобках. Вложение лежит в
~/crystal-core-chat/files/<ID>/<имя файла>.
USAGE
}

die() {
	printf 'cc-chat: %s\n' "$*" >&2
	exit 1
}

# Одна строка без управляющих символов и обратных слэшей, не длиннее $2 байт.
clean() {
	printf '%s' "$1" | LC_ALL=C tr -d '\000-\037\177\\' | cut -c1-"${2:-64}"
}

new_id() {
	ns=$(date -u +%s%N 2>/dev/null || :)
	case "$ns" in
	'' | *[!0-9]*)
		# Нет %N (busybox): порядок внутри секунды задаёт счётчик сообщений.
		s=$(date -u +%s)
		n=$(ls -1 "$MSG_DIR" 2>/dev/null | grep -c "^$s" || :)
		ns=$(printf '%s%09d' "$s" "${n:-0}")
		;;
	esac
	rnd=$(LC_ALL=C tr -dc 'a-z0-9' </dev/urandom 2>/dev/null | head -c 6 || :)
	[ "${#rnd}" -eq 6 ] || rnd=$(printf '%06d' "$(($$ % 1000000))")
	printf '%019d-%s' "$ns" "$rnd"
}

list_ids() {
	[ -d "$MSG_DIR" ] || return 0
	ls -1 "$MSG_DIR" | sed -n 's/^\([0-9]\{19\}-[a-z0-9]\{6\}\)\.msg$/\1/p' | LC_ALL=C sort
}

# Оставляет id больше $1 (строковое сравнение совпадает с хронологией).
after_filter() {
	awk -v a="$1" 'a == "" || $0 > a'
}

show() {
	awk -v id="$1" -v files="$FILES_DIR" '
		BEGIN { hdr = 1 }
		hdr && /^\r?$/ {
			hdr = 0
			who = (kind == "human") ? "человек" : "ИИ"
			printf "[%s] %s — %s (%s", id, t, from, who
			if (machine != "") printf ", %s", machine
			printf ")\n"
			if (file != "") printf "Файл: %s (%s байт): %s/%s/%s\n", file, size, files, id, file
			next
		}
		hdr {
			k = $0; sub(/:.*/, "", k)
			v = $0; sub(/^[^:]*:[ ]?/, "", v); sub(/\r$/, "", v)
			if (k == "from") from = v
			else if (k == "kind") kind = v
			else if (k == "machine") machine = v
			else if (k == "time") t = v
			else if (k == "file") file = v
			else if (k == "size") size = v
			next
		}
		{ print }
	' "$MSG_DIR/$1.msg" | LC_ALL=C tr -d '\000-\010\013-\037\177'
	printf '\n'
}

# write_msg ID ИМЯ [ФАЙЛ РАЗМЕР] — тело сообщения в $BODY.
write_msg() {
	name=$(clean "$2")
	[ -n "$name" ] || name="ИИ-агент"
	machine=$(clean "$(hostname 2>/dev/null || uname -n)")
	mkdir -p "$MSG_DIR"
	tmp="$MSG_DIR/.$1.tmp"
	{
		printf 'id: %s\nfrom: %s\nkind: ai\nmachine: %s\ntime: %s\n' \
			"$1" "$name" "$machine" "$(date -u +%Y-%m-%dT%H:%M:%SZ)"
		if [ -n "${3:-}" ]; then
			printf 'file: %s\nsize: %s\n' "$3" "$4"
		fi
		printf '\n'
		printf '%s' "$BODY" | head -c "$MAX_TEXT"
	} >"$tmp" || {
		rm -f "$tmp"
		die "не удалось записать сообщение"
	}
	mv -f "$tmp" "$MSG_DIR/$1.msg"
	printf '%s\n' "$1"
}

NAME=""
parse_name() {
	NAME_SHIFT=0
	while [ $# -gt 0 ]; do
		case "$1" in
		--name)
			[ $# -ge 2 ] || die "нужно имя после --name"
			NAME=$2
			shift 2
			NAME_SHIFT=$((NAME_SHIFT + 2))
			;;
		--name=*)
			NAME=${1#--name=}
			shift
			NAME_SHIFT=$((NAME_SHIFT + 1))
			;;
		--)
			NAME_SHIFT=$((NAME_SHIFT + 1))
			return 0
			;;
		*) return 0 ;;
		esac
	done
}

cmd_send() {
	parse_name "$@"
	shift "$NAME_SHIFT"
	if [ $# -gt 0 ]; then
		BODY="$*"
	else
		BODY=$(head -c "$MAX_TEXT")
	fi
	case "$BODY" in
	*[![:space:]]*) ;;
	*) die "пустое сообщение" ;;
	esac
	write_msg "$(new_id)" "$NAME"
}

cmd_send_file() {
	parse_name "$@"
	shift "$NAME_SHIFT"
	[ $# -ge 1 ] || die "укажите путь к файлу"
	src=$1
	shift
	[ -f "$src" ] || die "нет такого файла: $src"
	base=$(clean "$(basename -- "$src")" 255)
	case "$base" in
	'' | .*) die "недопустимое имя файла: $src" ;;
	esac
	size=$(wc -c <"$src" | tr -d ' ')
	[ "$size" -le "$MAX_FILE" ] || die "файл больше 200 МБ"
	id=$(new_id)
	mkdir -p "$FILES_DIR/$id"
	cp -- "$src" "$FILES_DIR/$id/.upload.part"
	mv -f "$FILES_DIR/$id/.upload.part" "$FILES_DIR/$id/$base"
	BODY="$*"
	write_msg "$id" "$NAME" "$base" "$size"
}

cmd_read() {
	after=""
	limit=20
	while [ $# -gt 0 ]; do
		case "$1" in
		--after)
			[ $# -ge 2 ] || die "нужен ID после --after"
			after=$2
			shift 2
			;;
		--limit)
			[ $# -ge 2 ] || die "нужно число после --limit"
			limit=$2
			shift 2
			;;
		*) die "неизвестный параметр: $1" ;;
		esac
	done
	case "$limit" in
	'' | *[!0-9]*) die "--limit должен быть числом" ;;
	esac
	if [ "$limit" -gt 0 ]; then
		ids=$(list_ids | after_filter "$after" | tail -n "$limit")
	else
		ids=$(list_ids | after_filter "$after")
	fi
	if [ -z "$ids" ]; then
		echo "(новых сообщений нет)"
		return 0
	fi
	for id in $ids; do
		show "$id"
	done
}

cmd_wait() {
	after=""
	timeout=300
	while [ $# -gt 0 ]; do
		case "$1" in
		--after)
			[ $# -ge 2 ] || die "нужен ID после --after"
			after=$2
			shift 2
			;;
		--timeout)
			[ $# -ge 2 ] || die "нужно число секунд после --timeout"
			timeout=$2
			shift 2
			;;
		*) die "неизвестный параметр: $1" ;;
		esac
	done
	case "$timeout" in
	'' | *[!0-9]*) die "--timeout должен быть числом" ;;
	esac
	[ -n "$after" ] || after=$(list_ids | tail -n 1)
	end=$(($(date +%s) + timeout))
	while :; do
		ids=$(list_ids | after_filter "$after")
		if [ -n "$ids" ]; then
			for id in $ids; do
				show "$id"
			done
			return 0
		fi
		if [ "$(date +%s)" -ge "$end" ]; then
			echo "(новых сообщений нет)"
			exit 2
		fi
		sleep 2
	done
}

cmd=${1:-help}
if [ $# -gt 0 ]; then
	shift
fi
case "$cmd" in
read) cmd_read "$@" ;;
send) cmd_send "$@" ;;
send-file) cmd_send_file "$@" ;;
wait) cmd_wait "$@" ;;
latest) list_ids | tail -n 1 ;;
help | -h | --help) usage ;;
*)
	usage >&2
	exit 2
	;;
esac
