# A GTK window with one of each element the Linux driver's real-desktop
# test acts on, each saying what was done to it.
import gi

gi.require_version("Gtk", "3.0")
from gi.repository import GLib, Gtk


class Fixture(Gtk.Window):
    def __init__(self):
        super().__init__(title="Fixture")
        self.set_default_size(480, 460)
        self.move(40, 40)
        box = Gtk.Box(orientation=Gtk.Orientation.VERTICAL, spacing=8)
        box.set_border_width(12)
        self.add(box)
        self.count = self.submits = 0
        button = Gtk.Button(label="Press me")
        button.connect("clicked", self.pressed)
        self.status = Gtk.Label(label="idle")
        self.entry = Gtk.Entry()
        self.entry.get_accessible().set_name("Name")
        check = Gtk.CheckButton(label="Remember")
        scale = Gtk.Scale.new_with_range(Gtk.Orientation.HORIZONTAL, 0, 100, 1)
        scale.set_value(10)
        scale.get_accessible().set_name("Volume")
        submit = Gtk.Button(label="Submit")
        submit.connect("clicked", self.submit)
        self.submitted = Gtk.Label(label="not submitted")
        password = Gtk.Entry()
        password.set_visibility(False)
        password.get_accessible().set_name("Password")
        details = Gtk.Button(label="Details")
        details.connect("clicked", self.details)
        # A change that comes a moment after its press, for a wait.
        later = Gtk.Button(label="Later")
        self.later = Gtk.Label(label="not yet")
        later.connect("clicked", lambda _: GLib.timeout_add(1500, self.done_later))
        # A table: a tree view, whose cells AT-SPI lists flat, without rows.
        store = Gtk.ListStore(str, str, str)
        for row in (("INV-1", "Acme", "100.00"), ("INV-2", "Globex", "200.00"), ("INV-3", "Initech", "300.00")):
            store.append(row)
        ledger = Gtk.TreeView(model=store)
        for i, title in enumerate(("Invoice", "Supplier", "Amount")):
            ledger.append_column(Gtk.TreeViewColumn(title, Gtk.CellRendererText(), text=i))
        ledger.get_accessible().set_name("Ledger")
        # A dropdown that is not a text field, saying what was chosen.
        search_by = Gtk.ComboBoxText()
        for option in ("Bank Name", "Bank Number", "Bank Code"):
            search_by.append_text(option)
        search_by.set_active(0)
        search_by.get_accessible().set_name("Search By")
        self.chose = Gtk.Label(label="none chosen")
        search_by.connect("changed", lambda c: self.chose.set_text("chose " + c.get_active_text()))
        for w in (button, self.status, self.entry, check, scale, submit, self.submitted, password, details, later, self.later, ledger, search_by, self.chose):
            box.pack_start(w, False, False, 0)
        self.connect("destroy", Gtk.main_quit)

    def pressed(self, _):
        self.count += 1
        self.status.set_text("pressed %d" % self.count)

    def submit(self, _):
        self.submits += 1
        self.submitted.set_text("submitted %d" % self.submits)

    def done_later(self):
        self.later.set_text("done later")
        return False

    def details(self, _):
        # A second window of the app, with a Close button, to be closed.
        w = Gtk.Window(title="Details", transient_for=self)
        w.set_default_size(240, 120)
        close = Gtk.Button(label="Close")
        close.connect("clicked", lambda _: w.destroy())
        w.add(close)
        w.show_all()


window = Fixture()
window.show_all()
Gtk.main()
