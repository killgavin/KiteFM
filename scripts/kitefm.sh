# KiteFM bash/zsh wrapper：離開後停在最後瀏覽的目錄。
# 把下面函式加入 ~/.bashrc 或 ~/.zshrc，並確認 kitefm 在 PATH 中。
kitefm() {
    local tmp
    tmp="$(mktemp)"
    command kitefm --cwd-file "$tmp" "$@"
    if [ -s "$tmp" ]; then
        local dir
        dir="$(cat "$tmp")"
        [ -d "$dir" ] && cd "$dir"
    fi
    rm -f "$tmp"
}
