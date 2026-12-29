// Package telegram asks a person's questions where they are. When a story
// asks a question (board.AskQuestion) it is sent to one person's Telegram
// chat with a button per option, a press or a reply answers it, and the
// message is edited once it is answered anywhere. It also carries the
// board's alarms: each raised alarm is sent once — the story's title, the
// agent and what is wrong — with the same sender rules, and its message is
// edited to show when the alarm clears. A program that says it cannot work is
// one message, edited until it carries on, with a button that asks it to try
// again. It is off unless a bot
// token and that person's numeric user id are both set. The standard library
// only: Telegram's HTTP API is a handful of JSON calls.
//
// The bot token is part of every URL Telegram is called on, and Go's net/http
// puts the URL in its errors, so nothing from a failed call is ever passed on
// without the token cut out (Service.call, the one place requests are made).
package telegram
