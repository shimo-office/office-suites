package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

// 轻文档没有可调用的插入接口：文字只能用编辑器自己的粘贴管线落到页面里。
// 与 doc-table / doc-image 同一条通道，区别是这里要允许「空段落」当目标——
// 新文档打开时正文就是一个空段落，任何以「现有文字」为前提的定位都会失效。
//
// 因此 text 允许空串，但语义不变：它仍然是写前核对（段落正文必须与请求完全一致，
// 空串表示「这一段现在确实是空的」）。写入后按段落顺序逐段比对，再导出 md 与刷新重读两份独立证据。

type lightDocInsertSpec struct {
	Paragraph int
	Anchor    string
	Position  string
	Content   []string
}

const (
	lightDocInsertMaxParagraphs = 100
	lightDocInsertMaxRunes      = 20000
	lightDocInsertMaxLineRunes  = 5000
)

func prepareLightDocInsert(payload map[string]any) (lightDocInsertSpec, error) {
	spec := lightDocInsertSpec{Paragraph: int(num(payload, "paragraph"))}
	if spec.Paragraph < 1 {
		return spec, errors.New("payload.paragraph 必须是 1 起的段落序号")
	}
	// text 必须显式给出：缺字段和"传了空串"是两件事，混在一起会让空文档的核对变成猜测。
	rawAnchor, ok := payload["text"]
	if !ok {
		return spec, errors.New(`payload.text 必填：目标段落当前正文，用于写前核对；目标段落为空时传 ""`)
	}
	anchor, isString := rawAnchor.(string)
	if !isString {
		return spec, errors.New("payload.text 必须是字符串（目标段落当前正文；空段落传 \"\"）")
	}
	spec.Anchor = anchor
	if strings.ContainsAny(anchor, "\r\n") {
		return spec, errors.New("payload.text 只能是单段正文，不能包含换行")
	}

	spec.Position = strings.ToLower(strings.TrimSpace(str(payload, "position")))
	if spec.Position == "" {
		spec.Position = "replace"
	}
	switch spec.Position {
	case "replace", "after":
	case "before":
		return spec, errors.New(`position 不接受 before：要在某段之前插入，请对上一段用 after；第 1 段要写在开头，请用 replace`)
	default:
		return spec, errors.New("position 只接受 replace（默认，整段替换）或 after（在该段之后新增段落）")
	}

	switch content := payload["content"].(type) {
	case string:
		spec.Content = []string{content}
	case []any:
		for _, item := range content {
			line, ok := item.(string)
			if !ok {
				return spec, errors.New("content 数组的每一项都必须是字符串")
			}
			spec.Content = append(spec.Content, line)
		}
	default:
		return spec, errors.New(`payload.content 必填：字符串或字符串数组，每一项按一段写入，例如 ["第一段","第二段"]`)
	}
	if len(spec.Content) == 0 {
		return spec, errors.New("payload.content 不能为空")
	}
	if len(spec.Content) > lightDocInsertMaxParagraphs {
		return spec, fmt.Errorf("单次最多写入 %d 段，请求为 %d 段", lightDocInsertMaxParagraphs, len(spec.Content))
	}
	total, nonEmpty := 0, 0
	for i, line := range spec.Content {
		if strings.ContainsAny(line, "\r\n") {
			return spec, fmt.Errorf("content 第 %d 项包含换行：每项按一段写入，多段请拆成数组", i+1)
		}
		n := len([]rune(line))
		if n > lightDocInsertMaxLineRunes {
			return spec, fmt.Errorf("content 第 %d 项 %d 字，超过单段上限 %d 字", i+1, n, lightDocInsertMaxLineRunes)
		}
		if strings.TrimSpace(line) != "" {
			nonEmpty++
		}
		total += n
	}
	if nonEmpty == 0 {
		return spec, errors.New("payload.content 至少要有一段非空正文")
	}
	if total > lightDocInsertMaxRunes {
		return spec, fmt.Errorf("单次写入 %d 字，超过上限 %d 字", total, lightDocInsertMaxRunes)
	}
	return spec, nil
}

// lightDocInsertExpected 按页面段落顺序算出写入后的期望结果。
// 用它做断言而不是「包含关系」，才能同时证明新增、原有段落未丢、顺序未乱。
func lightDocInsertExpected(before []string, spec lightDocInsertSpec) []string {
	at := spec.Paragraph - 1
	expected := make([]string, 0, len(before)+len(spec.Content))
	if spec.Position == "after" {
		expected = append(expected, before[:at+1]...)
	} else {
		expected = append(expected, before[:at]...)
	}
	expected = append(expected, spec.Content...)
	expected = append(expected, before[at+1:]...)
	return expected
}

func diffParagraphTexts(expected, actual []string) string {
	for i := 0; i < len(expected) && i < len(actual); i++ {
		if expected[i] != actual[i] {
			return fmt.Sprintf("第%d段期望「%s」，实际「%s」", i+1, truncateRunes(expected[i], 30), truncateRunes(actual[i], 30))
		}
	}
	if len(expected) != len(actual) {
		return fmt.Sprintf("段落数期望 %d 段，实际 %d 段", len(expected), len(actual))
	}
	return ""
}

func lightDocParagraphsJS() string {
	return `(()=>{const ce=document.querySelector('` + lightDocEditorSelector + `');if(!ce)return {ok:false,error:'正文编辑器未就绪'};const ps=Array.from(ce.querySelectorAll('p.hk-paragraph-node'));return {ok:true,texts:ps.map(p=>(p.innerText||'').replace(/\r?\n$/,'')),count:ps.length}})()`
}

func (b *phase3EditorBrowser) lightDocParagraphTexts() ([]string, error) {
	v, err := b.Eval(lightDocParagraphsJS())
	if err != nil {
		return nil, err
	}
	m, ok := v.(map[string]any)
	if !ok || m["ok"] == false {
		return nil, fmt.Errorf("读取全文段落失败：%v", m["error"])
	}
	raw, _ := m["texts"].([]any)
	texts := make([]string, 0, len(raw))
	for _, item := range raw {
		texts = append(texts, fmt.Sprint(item))
	}
	return texts, nil
}

// 段落位置：空段落没有可用的文字节点，用几何位置点进去（与真人操作同一条路径）。
func lightDocParagraphBoxJS(paragraph int) string {
	return `(()=>{const ce=document.querySelector('` + lightDocEditorSelector + `');if(!ce)return {ok:false,error:'正文编辑器未就绪'};const ps=Array.from(ce.querySelectorAll('p.hk-paragraph-node'));const p=ps[` + fmt.Sprint(paragraph-1) + `];if(!p)return {ok:false,error:'目标段落不存在'};const r=p.getBoundingClientRect();if(!r.height)return {ok:false,error:'目标段落不可见'};return {ok:true,x:r.x+Math.min(20,r.width/2),y:r.y+r.height/2}})()`
}

// 整段选中后粘贴：编辑器会把选区内容整体替换掉，这就是 replace 的实现方式。
// 空段落的选区为空，粘贴等价于把内容写进这一段。
func lightDocSelectParagraphJS(paragraph int, text string) string {
	spec, _ := json.Marshal(map[string]any{"paragraph": paragraph, "text": text})
	return `(()=>{const spec=` + string(spec) + `;const ce=document.querySelector('` + lightDocEditorSelector + `');if(!ce)return {ok:false,error:'正文编辑器未就绪'};
const ps=Array.from(ce.querySelectorAll('p.hk-paragraph-node'));const p=ps[spec.paragraph-1];if(!p)return {ok:false,error:'目标段落不存在'};
const text=(p.innerText||'').replace(/\r?\n$/,'');if(text!==spec.text)return {ok:false,error:'目标段落正文不匹配请求'};
ce.focus();const r=document.createRange();r.selectNodeContents(p);const sel=window.getSelection();sel.removeAllRanges();sel.addRange(r);document.dispatchEvent(new Event('selectionchange'));
return {ok:true,selected:sel.toString(),lineID:p.getAttribute('data-hk-line-id')}})()`
}

// pressEnter 在光标处回车：段尾回车会在下方生成一个空段落，接着粘贴就是干净的"新增段落"。
func (b *phase3EditorBrowser) pressEnter() error {
	base := map[string]any{"key": "Enter", "code": "Enter", "windowsVirtualKeyCode": 13, "nativeVirtualKeyCode": 13, "text": "\r", "unmodifiedText": "\r"}
	down := map[string]any{"type": "keyDown"}
	up := map[string]any{"type": "keyUp", "key": "Enter", "code": "Enter", "windowsVirtualKeyCode": 13, "nativeVirtualKeyCode": 13}
	for key, val := range base {
		down[key] = val
	}
	b.nextID++
	if _, err := b.ws.Call(b.nextID, "Input.dispatchKeyEvent", down, 10*time.Second); err != nil {
		return err
	}
	b.nextID++
	_, err := b.ws.Call(b.nextID, "Input.dispatchKeyEvent", up, 10*time.Second)
	return err
}

func lightDocTextPasteJS(lines []string) string {
	var html strings.Builder
	for _, line := range lines {
		html.WriteString("<p>" + escapeHTMLEntities(line) + "</p>")
	}
	htmlRaw, _ := json.Marshal(html.String())
	plainRaw, _ := json.Marshal(strings.Join(lines, "\n"))
	return lightDocPasteJSHeader + `dt.setData('text/html',` + string(htmlRaw) + `);dt.setData('text/plain',` + string(plainRaw) + `);const ev=new ClipboardEvent('paste',{clipboardData:dt,bubbles:true,cancelable:true});ce.dispatchEvent(ev);return {ok:true}})()`
}

func normalizeWhitespace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// doc-insert：把文字写进轻文档。replace=整段替换（空段落即填空），after=在该段之后新增段落。
func (a *App) cmdPhase3LightDocInsert() error {
	if len(a.Pos) != 1 {
		return errors.New("doc-insert 需要一个轻文档链接（/docs/）")
	}
	args, err := phase2Args(a.opt("--payload"))
	if err != nil {
		return err
	}
	payload, err := phase2ObjectArg(args)
	if err != nil {
		return err
	}
	spec, err := prepareLightDocInsert(payload)
	if err != nil {
		return err
	}
	target, err := a.phase2Target(a.Pos[0])
	if err != nil {
		return err
	}
	if !phase3SameOrigin(target, a.Origin) {
		return errors.New("目标 origin 不符，未写入")
	}
	if !isLightDocURL(target) {
		return errors.New("目标不是轻文档（/docs/）；文稿正文请用 document-replace")
	}
	guid := guidFromURL(target)
	dir, err := a.phase3EvidenceDir(a.opt("--out"))
	if err != nil {
		return err
	}
	run, err := a.lightDocStart("doc-insert", target, guid, dir, spec)
	if err != nil {
		return err
	}
	defer run.close()

	beforePath, beforeExport, err := a.lightDocExportMarkdown(guid, filepath.Join(dir, "before"))
	if err != nil {
		return run.fail(fmt.Errorf("导出改前内容失败：%w", err))
	}
	userID, err := a.currentLightDocUserID()
	if err != nil {
		return run.fail(err)
	}
	b, err := openLightDoc(target, userID)
	if err != nil {
		return run.fail(err)
	}
	run.browser = b

	before, err := b.lightDocParagraphTexts()
	if err != nil {
		return run.fail(err)
	}
	if spec.Paragraph > len(before) {
		return run.fail(fmt.Errorf("目标段落不存在：全文共 %d 段，请求第 %d 段", len(before), spec.Paragraph))
	}
	if got := before[spec.Paragraph-1]; got != spec.Anchor {
		return run.fail(fmt.Errorf("目标段落正文不匹配请求：第%d段实际为「%s」，共%d段；未执行写入", spec.Paragraph, truncateRunes(got, 40), len(before)))
	}
	expected := lightDocInsertExpected(before, spec)
	if err = b.Capture(filepath.Join(dir, "before.png")); err != nil {
		return run.fail(err)
	}

	// 定位：空段落没有文字节点，只能点进去；有文字时用 Range 精确落位。
	// after 先回车撑出一个空段落，粘贴才不会并进目标段（实测并段会成为「原文+新文」）。
	run.attempt = true
	if spec.Position == "after" {
		if spec.Anchor != "" {
			if _, err = b.Eval(lightDocCursorJS(spec.Paragraph, spec.Anchor, "after")); err != nil {
				return run.fail(fmt.Errorf("定位段尾光标失败：%w", err))
			}
		} else if err = b.clickParagraphCenter(spec.Paragraph); err != nil {
			return run.fail(fmt.Errorf("点选空段落失败：%w", err))
		}
		time.Sleep(300 * time.Millisecond)
		if err = b.pressEnter(); err != nil {
			return run.fail(fmt.Errorf("在段尾回车失败：%w", err))
		}
		time.Sleep(400 * time.Millisecond)
	} else if spec.Anchor != "" {
		if _, err = b.Eval(lightDocSelectParagraphJS(spec.Paragraph, spec.Anchor)); err != nil {
			return run.fail(fmt.Errorf("选中目标段落失败：%w", err))
		}
	} else if err = b.clickParagraphCenter(spec.Paragraph); err != nil {
		return run.fail(fmt.Errorf("点选空段落失败：%w", err))
	}
	time.Sleep(300 * time.Millisecond)
	if _, err = b.Eval(lightDocTextPasteJS(spec.Content)); err != nil {
		return run.fail(fmt.Errorf("派发写入粘贴失败：%w", err))
	}
	b.settleLightDoc()

	actual, err := b.lightDocParagraphTexts()
	if err != nil {
		return run.fail(err)
	}
	if diff := diffParagraphTexts(expected, actual); diff != "" {
		return run.fail(fmt.Errorf("页面段落与期望不一致（%s）；实际 %d 段：%s", diff, len(actual), paragraphPreview(actual)))
	}
	if err = b.Capture(filepath.Join(dir, "after.png")); err != nil {
		return run.fail(err)
	}
	afterPath, afterExport, err := a.lightDocExportMarkdown(guid, filepath.Join(dir, "after"))
	if err != nil {
		return run.fail(fmt.Errorf("导出写后内容失败：%w", err))
	}
	normalizedExport := normalizeWhitespace(afterExport)
	for _, line := range spec.Content {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if !strings.Contains(normalizedExport, normalizeWhitespace(line)) {
			return run.fail(fmt.Errorf("导出物里找不到写入内容「%s」，服务端可能未保存", truncateRunes(line, 30)))
		}
	}
	if err = b.reloadLightDoc(userID); err != nil {
		return run.fail(err)
	}
	reloaded, err := b.lightDocParagraphTexts()
	if err != nil {
		return run.fail(err)
	}
	if diff := diffParagraphTexts(expected, reloaded); diff != "" {
		return run.fail(fmt.Errorf("刷新后段落与期望不一致（%s），写入未持久化", diff))
	}
	if err = b.Capture(filepath.Join(dir, "reload.png")); err != nil {
		return run.fail(err)
	}

	result := map[string]any{"ok": true, "verified": true, "action": "doc-insert", "target": target, "spec": spec,
		"paragraphsBefore": len(before), "paragraphsAfter": len(reloaded), "inserted": len(spec.Content),
		"beforeArtifact": beforePath, "afterArtifact": afterPath, "afterReload": true, "evidenceDir": dir,
		"verificationScope": "全文段落逐段比对 + 导出 md 含写入内容 + 刷新后段落与期望一致"}
	_ = beforeExport
	if err = phase3WriteEvidence(filepath.Join(dir, "result.json"), result); err != nil {
		return err
	}
	return a.printJSON(result)
}

func (b *phase3EditorBrowser) clickParagraphCenter(paragraph int) error {
	v, err := b.Eval(lightDocParagraphBoxJS(paragraph))
	if err != nil {
		return err
	}
	m, ok := v.(map[string]any)
	if !ok || m["ok"] == false {
		return fmt.Errorf("%v", m["error"])
	}
	return b.clickPoint(num(m, "x"), num(m, "y"))
}

func paragraphPreview(texts []string) string {
	parts := make([]string, 0, len(texts))
	for i, t := range texts {
		if i >= 6 {
			parts = append(parts, "…")
			break
		}
		parts = append(parts, fmt.Sprintf("%d:「%s」", i+1, truncateRunes(t, 20)))
	}
	return strings.Join(parts, " ")
}
