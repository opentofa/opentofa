# __tofa_find looks in the table for a type and a name, and gives the kind of value.
__tofa_find() {
    local line
    for line in "${about[@]}"; do
        if [[ $line == "$1|$2|"* ]]; then
            kind=${line#"$1|$2|"}
            kind=${kind%%"|"*}
            return 0
        fi
    done
    kind=''
    return 1
}

# __tofa_open tells whether an option can come now.
__tofa_open() {
    [[ -z $closed ]]
}

# __tofa_read reads the words before the one to complete.
__tofa_read() {
    local word
    name='' pending='' moved='' closed='' fresh=1 seen=0
    __tofa_about ''
    for word in "$@"; do
        if [[ -n $pending ]]; then
            pending='' moved=${moved:+1}
        elif [[ $word == -- ]] && __tofa_open; then
            closed=1
        elif [[ $word == -?* ]] && __tofa_open; then
            word=${word#-}
            word=${word#-}
            # The value is the next word, unless it follows an equals sign.
            __tofa_find option "$word" && pending=$kind
            [[ $word == chdir ]] && moved=next
            [[ $word == chdir=* ]] && moved=1
            [[ -n $name ]] && fresh=''
        elif [[ -n $fresh ]] && __tofa_find subcommand "$word"; then
            name="${name:+$name }$word" closed='' seen=0
            __tofa_about "$name"
        elif [[ -z $name ]]; then
            return 1
        else
            fresh='' seen=$((seen + 1))
        fi
    done
    return 0
}

# __tofa_expect tells what the word to complete is: the options, or a kind of value.
__tofa_expect() {
    expected='' kind=''
    if [[ -n $pending ]]; then
        kind=$pending
    elif [[ $1 == -*=* ]] && __tofa_open; then
        expected=${1%%=*}
        expected=${expected#-}
        __tofa_find option "${expected#-}"
        expected=value
    elif [[ $1 == -* ]] && __tofa_open; then
        expected=options
    else
        [[ -n $fresh ]] && expected=subcommands
        [[ -z $name ]] || __tofa_find argument "$seen" || __tofa_find argument ...
    fi
    # The paths start from the directory of -chdir, which is not the one of the shell.
    if [[ $moved == 1 && ( $kind == files || $kind == directories ) ]]; then
        kind=''
    fi
}

# __tofa_about gives what can follow the name of a command. Each line has a type, a
# name, the kind of its value and a text.
__tofa_about() {
    case $1 in
@TABLE@
    esac
}
