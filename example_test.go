package terset_test

import (
	"fmt"
	"log"
	"strings"

	terset "github.com/stackdeckhq/terset-go"
)

func ExampleEncode() {
	data, err := terset.ParseJSON([]byte(`{"team":"core","users":[
		{"id":"u1","name":"Ada","role":"admin"},
		{"id":"u2","name":"Ben","role":"ops"},
		{"id":"u3","name":"Chen"}
	]}`))
	if err != nil {
		log.Fatal(err)
	}
	text, err := terset.Encode(data)
	if err != nil {
		log.Fatal(err)
	}
	// Send the fitted rules with the data so the model can read it.
	rules, err := terset.RulesFor(text)
	if err != nil {
		log.Fatal(err)
	}
	decoded, err := terset.Decode(text)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(strings.ReplaceAll(text, "\t", "|"))
	fmt.Println("has rules:", rules != "")
	fmt.Println("same data:", decoded.Equal(data))
	// Output:
	// team: core
	// users[3]:
	// id|name|role
	// u1|Ada|admin
	// u2|Ben|ops
	// u3|Chen|
	// has rules: true
	// same data: true
}

func ExampleMarshal() {
	type user struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	text, err := terset.Marshal([]user{{"a7", "Ada"}, {"c2", "Ben"}, {"k9", "Chen"}})
	if err != nil {
		log.Fatal(err)
	}
	var back []user
	if err := terset.Unmarshal(text, &back); err != nil {
		log.Fatal(err)
	}
	fmt.Println(strings.ReplaceAll(text, "\t", "|"))
	fmt.Println(back)
	// Output:
	// [3]
	// id|name
	// a7|Ada
	// c2|Ben
	// k9|Chen
	// [{a7 Ada} {c2 Ben} {k9 Chen}]
}

func ExampleWritePrompt() {
	columns := []terset.WriteColumn{
		{Path: "id", Type: terset.ColumnString},
		{Path: "qty", Type: terset.ColumnNumber},
		{Path: "address.city", Type: terset.ColumnString},
	}
	// Send the prompt as the system message.
	prompt, err := terset.WritePrompt(columns, nil)
	if err != nil {
		log.Fatal(err)
	}
	header := prompt[strings.LastIndex(prompt, "\n")+1:]
	fmt.Println(strings.ReplaceAll(header, "\t", "|"))

	answer := "a1\t2\tLisbon\nb2\t5\t\nEND_ROWS"
	rows, err := terset.ReadRows(answer, columns, nil)
	if err != nil {
		log.Fatal(err)
	}
	for _, row := range rows {
		line, err := terset.ObjectValue(row).ToCompactJSON()
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(line)
	}
	// Output:
	// id|qty|address.city
	// {"id":"a1","qty":2,"address":{"city":"Lisbon"}}
	// {"id":"b2","qty":5}
}

func ExampleNewRowScanner() {
	columns := []terset.WriteColumn{
		{Path: "id", Type: terset.ColumnString},
		{Path: "ok", Type: terset.ColumnBoolean},
	}
	stream := strings.NewReader("a1\ttrue\nb2\tfalse\nEND_ROWS\n") // the model's answer
	scanner, err := terset.NewRowScanner(stream, columns, nil)
	if err != nil {
		log.Fatal(err)
	}
	var staged []*terset.Object
	for scanner.Next() {
		staged = append(staged, scanner.Row())
	}
	// Keep the rows only when the whole answer was valid.
	if err := scanner.Err(); err != nil {
		log.Fatal(err)
	}
	fmt.Println(len(staged), "rows")
	// Output: 2 rows
}

func ExampleCreateLog() {
	columns := []terset.LogColumn{
		{Path: "sku", Type: terset.ColumnString},
		{Path: "qty", Type: terset.ColumnNumber},
	}
	text, err := terset.CreateLog(columns, nil)
	if err != nil {
		log.Fatal(err)
	}
	record, err := terset.ParseJSON([]byte(`{"sku":"ABC","qty":4}`))
	if err != nil {
		log.Fatal(err)
	}
	// Earlier bytes never change, so a prompt cache keeps working.
	text, err = terset.AppendLog(text, []terset.Value{record})
	if err != nil {
		log.Fatal(err)
	}
	data, err := terset.ReadLog(text)
	if err != nil {
		log.Fatal(err)
	}
	sku, _ := data.Records[0].Get("sku")
	name, _ := sku.StringVal()
	fmt.Println(len(data.Records), name)
	// Output: 1 ABC
}
