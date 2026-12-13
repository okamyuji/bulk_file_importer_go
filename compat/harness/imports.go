package main

import (
	"fmt"
	"strings"
)

const (
	salesHeader  = "recorded_on,customer_code,product_code,quantity,unit_price,amount,memo\n"
	ledgerHeader = "posted_on,account_code,debit,credit,description\n"
)

var pngBytes = "\x89PNG\r\n\x1a\n" + strings.Repeat("\x00\x01\x02binary", 200)

func mp4(size int) string {
	head := "\x00\x00\x00\x18ftypmp42\x00\x00\x00\x00mp42isom"
	return head + strings.Repeat("0123456789abcdef", (size-len(head))/16+1)[:size-len(head)]
}

func runImports(c *client, st *state) {
	const path = "/api/v1/file_imports"
	alice, bob := c.vars["alice"], c.vars["bob"]
	c.json("index empty", "GET", path, alice, "")
	c.json("index unauthenticated", "GET", path, "", "")
	c.json("create unauthenticated", "POST", path, "", `{}`)
	c.json("create empty", "POST", path, alice, `{}`)
	c.json("create file as string", "POST", path, alice, `{"file":"x","target_kind":"sales_record"}`)
	csv := func(body string) part { return part{"file", "data.csv", "text/csv", body} }
	kind := func(v string) part { return part{name: "target_kind", body: v} }
	row := func(i int) string {
		return fmt.Sprintf("2026-01-%02d,C%d,P%d,%d,%d.5,%d,メモ%d\n", i%28+1, i, i, i%9, i%100+1, i, i)
	}
	c.upload("create no file", alice, kind("sales_record"))
	c.upload("create no target", alice, csv(salesHeader))
	c.upload("create blank target", alice, csv(salesHeader), kind(""))
	c.upload("create bad target", alice, csv(salesHeader), kind("nope"))
	c.upload("create header mismatch", alice, csv("a,b\n1,2\n"), kind("sales_record"))
	c.upload("create csv for binary target", alice, csv(salesHeader), kind("binary_asset"))
	c.upload("create png for csv target", alice, part{"file", "a.png", "image/png", pngBytes}, kind("sales_record"))
	c.upload("create wrong input kind", alice, csv(salesHeader), kind("sales_record"), part{name: "input_kind", body: "binary"})
	c.upload("create text", alice, part{"file", "a.txt", "text/plain", "hello"}, kind("sales_record"))

	c.upload("create long file name", alice, part{"file", strings.Repeat("a", 252) + ".csv", "text/csv", salesHeader}, kind("sales_record"))
	c.upload("create file part without filename", alice, part{name: "file", body: salesHeader}, kind("sales_record"))

	var ids []string
	add := func(name string, parts ...part) string {
		id := c.upload(name, alice, parts...)
		if id != "0" {
			st.waitIdle()
			ids = append(ids, id)
			c.json("show after "+name, "GET", path+"/"+id, alice, "")
		}
		return id
	}
	add("sales ok", csv(salesHeader+row(1)+row(2)+row(3)), kind("sales_record"))
	add("sales bom crlf", csv("\ufeff"+strings.ReplaceAll(salesHeader+row(4)+"\n \n"+row(5), "\n", "\r\n")), kind("sales_record"), part{name: "input_kind", body: "csv"})
	add("sales partial errors", csv(salesHeader+row(6)+
		"bad,C,P,1,1,1,\n2026-01-01,,P,1,1,1,\n2026-01-01,C,P,-1,1,1,\n2026-01-01,C,P,x,y,z,\n"+
		"2026-01-01,"+strings.Repeat("c", 33)+",P,1,1,1,\n2026-01-01,C,P,1,99999999999999,1,\n2026-01-01,C,P,9999999999,1,1,\n"+
		"2026-01-01,C,P,1,1,1,"+strings.Repeat("m", 300)+"\n2026-01-01,C,P,1,1.005,-2.675,ok\n"), kind("sales_record"))
	add("sales duplicate rows", csv(salesHeader+row(7)+row(7)+row(7)), kind("sales_record"))
	add("sales header only", csv(salesHeader), kind("sales_record"))
	add("sales all bad", csv(salesHeader+"x\n"), kind("sales_record"))
	add("sales quoted", csv(salesHeader+"2026-01-01,C,P,1,1,1,\"a,\"\"b\"\"\"\n2026-01-02,C,P,1,1,1,a\"b\n2026/2/3,C,P,\"1,000\",\"1,000.5\",1,x\n"), kind("sales_record"))
	var big strings.Builder
	for i := range 4500 {
		big.WriteString(row(i))
	}
	add("sales three chunks", csv(salesHeader+big.String()), kind("sales_record"))
	add("ledger", csv(ledgerHeader+"2026-01-01,100,10,0,d\n2026-01-01,100,0,0,d\n2026-01-01,100,,5.5,\n2026-01-01,12345678901234567,1,0,long\n,100,1,1,\n"), kind("ledger_entry"))
	add("ledger invalid utf8", csv(ledgerHeader+"2026-01-01,100,10,0,\xff\xfe\n2026-01-02,100,10,0,ok\n"), kind("ledger_entry"))
	add("sales shift_jis body", csv(salesHeader+"2026-01-01,C,P,1,1,1,\x93\x8c\x8b\x9e\n"), kind("sales_record"))
	add("sales unusual values", csv(salesHeader+"2026-01-01,C,P,1,NaN,1,nan\n2026-01-02,C,P,1,Infinity,1,inf\n99999-01-02,C,P,1,1,1,far\n0000-01-02,C,P,1,1,1,zero\n2026-01-03,😀,P,1,1e3,1_000.5,emoji\n2026-01-04,C,P,+5,-0,.5,signs\n"), kind("sales_record"))
	add("sales cr only", csv(strings.ReplaceAll(salesHeader+row(1), "\n", "\r")), kind("sales_record"))
	add("sales long line", csv(salesHeader+row(1)+strings.Repeat("x", 1<<20)+"\n"), kind("sales_record"))
	add("sales multiline memo at a boundary", csv(salesHeader+strings.Repeat(row(11), 1999)+"2026-01-01,C,P,1,1,1,\"a\n\nb\"\n"+row(12)+"bad\n"), kind("sales_record"))
	add("sales memo that ends with a comma", csv(salesHeader+strings.Repeat(row(13), 1998)+"2026-01-01,C,P,1,1,1,\"Tokyo,\"\n\n2026-01-02,C,P,1,1,1,\"p\n\nq\"\n2026-01-03,C,P,5\",1,1,\"r\ns\"\n"+row(14)), kind("sales_record"))
	add("sales chunk bytes", csv(salesHeader+strings.Repeat(strings.Repeat("x", 1<<20-1)+"\n", 9)+row(10)), kind("sales_record"))
	add("sales unclosed quote", csv(salesHeader+"2026-01-01,C,P,1,1,1,\"m1\n"+row(2)+"2026-01-03,C,P,1,1,1,\"m3\"\n2026-01-04,C,P,1,1,1,\"a\nb\"\n"), kind("sales_record"))
	add("sales cr inside lf", csv(salesHeader+"2026-01-01,C,P,1,1,1,m1\r2026-01-02,C,P,1,1,1,m2\n2026-01-03,C,P,1,1,1,m3\n"), kind("sales_record"))
	add("sales extra columns", csv(salesHeader+"2026-01-01,C,P,1,1,1,x,, \n2026-01-02,C,P,1,1,1,x,y\n2026-01-03,C,P,1,1\n"), kind("sales_record"))
	add("sales huge exponents", csv(salesHeader+"2026-01-01,C,P,1,1e1000000,1,x\n2026-01-01,C,P,1,1,1e-1002,x\n2026-01-01,C,P,1,1e999,1,x\n2026-01-01,C,P,1,1e-1001,1,x\n"), kind("sales_record"))
	add("sales malformed", csv(salesHeader+"2026-01-01,C,P,1,1,1,ok\n2026-01-01,C,P,1,1,1,\"open\n"), kind("sales_record"))
	add("sales japanese name", part{"file", "売上 é ß.csv", "text/csv", salesHeader + row(8)}, kind("sales_record"))
	add("sales percent name", part{"file", "C:\\dir\\a%20b.csv", "text/csv", salesHeader + row(9)}, kind("sales_record"))
	c.upload("create invalid utf8 name", alice, part{"file", "\xff.csv", "text/csv", salesHeader}, kind("sales_record"))
	c.upload("create nul name", alice, part{"file", "a\x00b.csv", "text/csv", salesHeader}, kind("sales_record"))
	c.upload("create invalid utf8 target", alice, csv(salesHeader), kind("\xff"))
	add("png", part{"file", "写真 1.png", "image/png", pngBytes}, kind("binary_asset"))
	add("mp4 two chunks", part{"file", "v.mp4", "application/octet-stream", mp4(9 << 20)}, kind("binary_asset"), part{name: "input_kind", body: "binary"})
	c.upload("csv empty file", alice, csv(""), kind("sales_record"))
	st.waitIdle()

	c.json("index", "GET", path, alice, "")
	c.json("index other user", "GET", path, bob, "")
	c.json("index json suffix", "GET", path+".json", alice, "")
	c.json("show other user", "GET", path+"/"+ids[0], bob, "")
	c.json("show missing", "GET", path+"/999999", alice, "")
	c.json("show non numeric", "GET", path+"/abc", alice, "")
	c.json("show numeric prefix", "GET", path+"/"+ids[0]+"abc", alice, "")
	c.json("show huge", "GET", path+"/99999999999999999999999", alice, "")
	c.json("retry nothing failed", "POST", path+"/"+ids[0]+"/retry", alice, "")
	c.json("retry other user", "POST", path+"/"+ids[0]+"/retry", bob, "")
	c.json("retry missing", "POST", path+"/999999/retry", alice, "")
	c.json("retry unauthenticated", "POST", path+"/"+ids[0]+"/retry", "", "")
	c.json("retry get", "GET", path+"/"+ids[0]+"/retry", alice, "")
	c.json("file_import delete", "DELETE", path+"/"+ids[0], alice, "")

	st.markChunkFailed(ids[0], "processing")
	c.json("retry while processing", "POST", path+"/"+ids[0]+"/retry", alice, "")
	st.markChunkFailed(ids[0], "failed")
	c.json("show with failed chunk", "GET", path+"/"+ids[0], alice, "")
	c.json("retry failed", "POST", path+"/"+ids[0]+"/retry", alice, "")
	st.waitIdle()
	c.json("show after retry", "GET", path+"/"+ids[0], alice, "")

	st.markChunkFailed(ids[1], "failed")
	st.deleteObject("imports/csv/" + ids[1] + "/chunk_000000.csv")
	c.json("retry with missing object", "POST", path+"/"+ids[1]+"/retry", alice, "")
	st.waitIdle()
	c.json("show after missing object", "GET", path+"/"+ids[1], alice, "")
}
