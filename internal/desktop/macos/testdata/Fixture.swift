// The window the macOS real-desktop test acts on: one of each element the
// shared checks use, read through the Accessibility API. The test builds
// it with swiftc.
import AppKit

// Ledger is a table of invoices, read through the Accessibility API's
// rows, cells and column headers.
final class Ledger: NSObject, NSTableViewDataSource {
    let rows = [["INV-1", "Acme", "100.00"], ["INV-2", "Globex", "200.00"], ["INV-3", "Initech", "300.00"]]

    func numberOfRows(in tableView: NSTableView) -> Int { rows.count }

    func tableView(_ tableView: NSTableView, objectValueFor column: NSTableColumn?, row: Int) -> Any? {
        guard let column, let i = tableView.tableColumns.firstIndex(of: column) else { return nil }
        return rows[row][i]
    }
}

final class Fixture: NSObject, NSApplicationDelegate {
    let window = NSWindow(contentRect: NSRect(x: 200, y: 200, width: 420, height: 580),
                          styleMask: [.titled, .closable, .miniaturizable, .resizable], backing: .buffered, defer: false)
    let status = NSTextField(labelWithString: "idle")
    let name = NSTextField(string: "")
    let password = NSSecureTextField(string: "")
    let remember = NSButton(checkboxWithTitle: "Remember", target: nil, action: nil)
    let volume = NSSlider(value: 10, minValue: 0, maxValue: 100, target: nil, action: nil)
    let submitted = NSTextField(labelWithString: "not submitted")
    let later = NSTextField(labelWithString: "not yet")
    let chose = NSTextField(labelWithString: "none chosen")
    let ledger = Ledger()
    var presses = 0, submits = 0

    func applicationDidFinishLaunching(_ note: Notification) {
        // the Edit menu every Mac app has: Cmd+A, Cmd+C and Cmd+V go through it
        let main = NSMenu(), appItem = NSMenuItem(), editItem = NSMenuItem()
        main.addItem(appItem)
        main.addItem(editItem)
        let appMenu = NSMenu()
        appMenu.addItem(withTitle: "Quit Fixture", action: #selector(NSApplication.terminate(_:)), keyEquivalent: "q")
        appItem.submenu = appMenu
        let edit = NSMenu(title: "Edit")
        edit.addItem(withTitle: "Cut", action: #selector(NSText.cut(_:)), keyEquivalent: "x")
        edit.addItem(withTitle: "Copy", action: #selector(NSText.copy(_:)), keyEquivalent: "c")
        edit.addItem(withTitle: "Paste", action: #selector(NSText.paste(_:)), keyEquivalent: "v")
        edit.addItem(withTitle: "Select All", action: #selector(NSText.selectAll(_:)), keyEquivalent: "a")
        editItem.submenu = edit
        NSApp.mainMenu = main
        window.title = "Fixture"
        let press = NSButton(title: "Press me", target: self, action: #selector(pressed))
        let submit = NSButton(title: "Submit", target: self, action: #selector(submitPressed))
        name.setAccessibilityLabel("Name")
        name.placeholderString = "Name"
        volume.setAccessibilityLabel("Volume")
        password.setAccessibilityLabel("Password")
        password.placeholderString = "Password"
        // a change that comes a moment after its press, for a wait
        let laterButton = NSButton(title: "Later", target: self, action: #selector(laterPressed))
        let table = NSTableView()
        for title in ["Invoice", "Supplier", "Amount"] {
            let column = NSTableColumn(identifier: NSUserInterfaceItemIdentifier(title))
            column.title = title
            column.width = 120
            table.addTableColumn(column)
        }
        table.dataSource = ledger
        table.setAccessibilityLabel("Ledger")
        let scroll = NSScrollView()
        scroll.documentView = table
        scroll.hasVerticalScroller = true
        scroll.widthAnchor.constraint(equalToConstant: 380).isActive = true
        scroll.heightAnchor.constraint(equalToConstant: 110).isActive = true
        // a dropdown that is not a text field, saying what was chosen
        let searchBy = NSPopUpButton(frame: .zero, pullsDown: false)
        searchBy.addItems(withTitles: ["Bank Name", "Bank Number", "Bank Code"])
        searchBy.setAccessibilityLabel("Search By")
        searchBy.target = self
        searchBy.action = #selector(chosen(_:))
        let stack = NSStackView(views: [press, status, name, remember, volume, submit, submitted, password, laterButton, later, scroll, searchBy, chose])
        stack.orientation = .vertical
        stack.alignment = .leading
        stack.edgeInsets = NSEdgeInsets(top: 12, left: 12, bottom: 12, right: 12)
        name.widthAnchor.constraint(equalToConstant: 300).isActive = true
        password.widthAnchor.constraint(equalToConstant: 300).isActive = true
        window.contentView = stack
        window.makeKeyAndOrderFront(nil)
        NSApp.activate(ignoringOtherApps: true)
    }

    @objc func pressed() {
        presses += 1
        status.stringValue = "pressed \(presses)"
    }

    @objc func laterPressed() {
        DispatchQueue.main.asyncAfter(deadline: .now() + 1.5) { self.later.stringValue = "done later" }
    }

    @objc func chosen(_ sender: NSPopUpButton) {
        chose.stringValue = "chose \(sender.titleOfSelectedItem ?? "")"
    }

    @objc func submitPressed() {
        submits += 1
        submitted.stringValue = "submitted \(submits)"
    }
}

let app = NSApplication.shared
let delegate = Fixture()
app.delegate = delegate
app.setActivationPolicy(.regular)
app.run()
