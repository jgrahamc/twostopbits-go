# Two Stop Bits

The code of [Two Stop Bits](https://twostopbits.com/), a news site about retro
computing. It is a Go port of the original, which was written in Arc and based
on Hacker News' `news.arc` by way of Anarki.

It builds into one executable that contains the static files and needs nothing
else: no database, runtime or packages.

    make run

This needs Go 1.24 or later. It gets the latest code from the `main` branch,
builds it and starts the site. If GitHub can't be reached, it starts the code
that is there. `make start` doesn't get the latest code.

Put the settings for a server in a file called `local.mk`, which git ignores:

    DATA = /path/to/www
    ADDR = 127.0.0.1:8081
    FLAGS = -archive=false

`make build` only builds `./twostopbits`, which has these options:

| Option | Default | |
|---|---|---|
| `-data` | `www` | data directory, created if it doesn't exist |
| `-addr` | `:8080` | address to listen on |
| `-archive` | `true` | look for copies of stories in the Internet Archive |
| `-enforce-oversubmit` | `false` | limit how fast new users can post |

To build for a server from another machine:
`CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o twostopbits .`

## Setup

- **Admins:** create their accounts on the site first. Then put their user
  names in `www/admins`, separated by spaces or lines, and restart. Nobody can
  sign up with a name that is in this file.
- **Password reset email:** put the sender's address, SMTP server (`host` or
  `host:port`, using STARTTLS), user name and password in `www/app-email`, one
  per line. Put quotes around values with special characters.
- **Private site:** put `"user:password"` in `www/private-credentials`.
- **Proxy:** the site expects to be behind a Cloudflare Tunnel, or another proxy
  on the same machine or private network that provides HTTPS. Only connections
  from there can say who the visitor is, with `CF-Connecting-IP` or the last
  address in `X-Forwarded-For`. Use an address such as `127.0.0.1:8080` to
  accept nothing else.

## AppArmor

On a system with AppArmor, such as Ubuntu or Debian, the kernel can stop the
program from touching anything but its data, even if somebody finds a way to
take control of it. This makes a profile for the program in this directory and
the `DATA` in `local.mk`, and loads it in a mode that only reports:

    make -s apparmor | sudo tee /etc/apparmor.d/twostopbits
    sudo apparmor_parser -r -C /etc/apparmor.d/twostopbits

Restart the site, since only programs that start afterwards are covered, and
use it for a while. Anything the profile doesn't allow is in the kernel log:

    sudo journalctl -k | grep 'apparmor=.*twostopbits'

If there is nothing, enforce the profile. That needs no restart, and also
happens whenever the machine starts:

    sudo apparmor_parser -r /etc/apparmor.d/twostopbits

Do this again if the program or the data moves. The site can read but not change
`admins`, `private-credentials` and `app-email`. To stop using the profile, run
`sudo apparmor_parser -R /etc/apparmor.d/twostopbits` and delete the file.

## Moving from the Arc version

The data files are the same, so there is no conversion.

1. Stop the Arc server and make a backup of its `www` directory.
2. Start this version with `-data` set to that directory.

Delete `www/cooks` before the first start. The Arc version put login cookies in
links and logs. Everybody has to log in again.

To go back, stop this version and start the Arc one on the same directory. Only
one of them can run at a time. The Arc server gave up root privileges for user
2 (`setuid`) after opening its port; this one doesn't, so run it as a normal
user that owns the data directory. Users who logged in to this version, or
changed their password, can't log in to the Arc version, which doesn't know the
new password hashes. They can reset their password there.

## Where things are

| | |
|---|---|
| `main.go` | options, start and stop |
| `internal/site/ops.go` | **start here**: every path, who may use it, and its handler |
| `internal/site/site.go` | settings, loading, users and permissions |
| `internal/site/rank.go`, `vote.go`, `post.go`, `moderate.go` | the rules |
| `internal/site/background.go` | periodic jobs, and the list of merged tags |
| `internal/site/server.go` | requests, tokens against forgery, abuse limits |
| `internal/site/account.go`, `password.go` | login, sign-up, passwords and the limits on them |
| `internal/site/layout.go`, `display.go`, `html.go` | how pages and items look |
| `internal/site/lists.go`, `items.go`, `userpages.go`, `adminpages.go`, `feeds.go` | handlers |
| `internal/site/static` | images, styles and scripts |
| `internal/markup` | markdown, escaping, URLs |
| `internal/store` | data types and files |
| `internal/sexp` | the file format |

Everything is held in memory and written to files as it changes. One lock
protects all of it. Handlers run with the lock held and must not do anything
slow, such as using the network.

Text is escaped when it is stored, not when it is shown (as in the original,
and so in the existing data). Anything else that comes from a request has to go
through `markup.Escape` before it is written to a page.

## Tests

    make test

The files in `internal/markup/testdata` hold results of the original Arc
functions, to make sure text is still treated the same.

## Differences from the Arc version

Fixed:

- The downvote arrow sent an upvote.
- Saving a profile reset the theme to the default.
- The dark theme had no layout, because it imported a file that didn't exist.
- The `topcolor` setting had no effect. The old default, `b4b4b4`, still means
  that no color was chosen, and an empty field goes back to the theme's.
- In Safari, the numbers in lists of comments were on top of the vote arrows.
- Flags were lost on restart, unless something else changed the item.
- The `comment-kill` list was emptied on restart.
- Dead stories showed up in the feeds of their authors.
- The RSS feed used the `slash:` prefix without declaring it.
- After voting on a tag, year, site or search page, you ended up on an empty
  one.
- Search, tag, year and site pages wrote their input to the page unescaped, and
  `whence` could redirect to other sites.
- Vote links contained the login cookie, which also ended up in the logs.

- The export of personal data included the names and addresses of voters.
- Visitors could claim any address, to get around limits and bans.
- Passwords could be guessed without limit, and were stored as unsalted SHA-512
  hashes. They are now stored with PBKDF2, from the next login of each user.
- Changing a password didn't end sessions or ask for the old password.
- Password reset emails went to the address from the sign-up, even after it was
  changed in the profile. Changing it now takes the password.
- Anybody could sign up with the name of an admin who had no account.
- The data files could be read by all users of the server.
- Text, URLs and other fields could be of any length.

Changed:

- Links and forms have fixed addresses instead of random `fnid`s, so they don't
  expire or use memory, and "More" links can be bookmarked.
- All items and users are loaded at the start, not just the newest 15,000 items
  and the users seen since. Older items therefore appear in lists again.
- Pages aren't cached.
- The front page is ranked again after each vote and every 30 seconds, instead
  of one story at a time.
- Stories are looked up in the Internet Archive every hour, starting five minutes
  after the start, 25 at a time. All stories get their turn, not just the newest
  50. The Arc version did this once a day, and never if it was restarted more
  often. Tags are merged a minute after the start and then daily.
- New passwords need 8 characters.
- Search looks for words, not regular expressions, which could stall the site.
- Users can't post a comment that is only white space.
- Unknown items, users and pages give status 404 instead of 200.
- Request logs have a simpler format, and there is no `diag` log.

Added:

- The tags page has a graph of the tags that are used together. A line's
  thickness is the number of stories with both tags.
- Badges on user pages are in a trophy case instead of a column, with the next one
  to win in grey, and there is one for 586 karma.

Left out:

- The Arc prompt and the app editor, which ran code from the browser.
- What the site didn't use: creating polls (existing ones work), blogs, events.

## License

[Artistic License 2.0](LICENSE), the license of the original `news.arc` by Paul
Graham and Robert Morris, which this is a port of. See [copyright](copyright).
