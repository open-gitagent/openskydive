// Bank Account Controls: a small Swing form in the style of an ERP's Java
// forms, the second app of the bank-account test (the first is the web app
// beside it, main.go). A session records it once and plays it per row. Run
// from source (Java 11+):
//
//   java BankAccountControls.java [saved-file]
//
// Each save appends a line to saved-file (default forms-saved.csv in the
// working directory), the outcome a test checks. As the ERP does, the form
// refuses an account number saved before (a unique key), refuses a Cash GL
// Account its list of values does not hold, and says so only on its status
// line; the list of values shows the accounts by description, and two
// companies' operating accounts share one.
import java.awt.BorderLayout;
import java.awt.FlowLayout;
import java.awt.GridBagConstraints;
import java.awt.GridBagLayout;
import java.awt.Insets;
import java.awt.event.MouseAdapter;
import java.awt.event.MouseEvent;
import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Path;
import java.nio.file.StandardOpenOption;
import java.time.LocalDateTime;
import java.time.format.DateTimeFormatter;
import java.util.Arrays;
import java.util.Comparator;
import java.util.HashSet;
import java.util.Set;
import javax.swing.BorderFactory;
import javax.swing.JButton;
import javax.swing.JCheckBox;
import javax.swing.JComboBox;
import javax.swing.JComponent;
import javax.swing.JDialog;
import javax.swing.JFrame;
import javax.swing.JLabel;
import javax.swing.JPanel;
import javax.swing.JScrollPane;
import javax.swing.JTable;
import javax.swing.JTextField;
import javax.swing.ListSelectionModel;
import javax.swing.SwingUtilities;
import javax.swing.table.DefaultTableModel;

public class BankAccountControls {
    // The list of values, shown sorted by description.
    static final String[][] GL = {
        {"01.1110.100.000.000.000", "Cash - Operating"},
        {"02.1110.100.000.000.000", "Cash - Operating"},
        {"01.1110.100.000.000.001", "Cash - Operating (Old)"},
        {"01.1110.200.000.000.000", "Cash - Operating Canada"},
        {"01.1120.100.000.000.000", "Cash - Payroll"},
        {"01.1130.100.000.000.000", "Cash - Collections"},
    };
    static final String[] METHODS = {"", "Check", "EFT", "Wire"};

    final Path saved;
    final Set<String> numbers = new HashSet<>();
    final JFrame frame = new JFrame("Bank Account Controls");
    final JTextField number = new JTextField(20);
    final JTextField name = new JTextField(28);
    final JTextField gl = new JTextField(22);
    final JComboBox<String> method = new JComboBox<>(METHODS);
    final JTextField maxPayment = new JTextField(12);
    final JCheckBox zero = new JCheckBox("Allow Zero Payments");
    final JLabel status = new JLabel(" ");

    BankAccountControls(Path saved) throws IOException {
        this.saved = saved;
        if (Files.exists(saved)) {
            for (String line : Files.readAllLines(saved, StandardCharsets.UTF_8)) {
                String[] f = line.split(",", -1);
                if (f.length > 1) {
                    numbers.add(f[1]);
                }
            }
        }
    }

    public static void main(String[] args) throws Exception {
        Path saved = Path.of(args.length > 0 ? args[0] : "forms-saved.csv");
        BankAccountControls form = new BankAccountControls(saved);
        SwingUtilities.invokeAndWait(form::show);
    }

    void show() {
        frame.setDefaultCloseOperation(JFrame.EXIT_ON_CLOSE);
        JPanel fields = new JPanel(new GridBagLayout());
        fields.setBorder(BorderFactory.createTitledBorder("Bank Account"));
        JButton list = new JButton("...");
        list.setToolTipText("List of Values");
        list.getAccessibleContext().setAccessibleName("List of Values");
        list.addActionListener(e -> listOfValues());
        row(fields, 0, "Account Number", number, null);
        row(fields, 1, "Account Name", name, null);
        row(fields, 2, "Cash GL Account", gl, list);
        row(fields, 3, "Payment Method", method, null);
        row(fields, 4, "Maximum Payment", maxPayment, null);
        GridBagConstraints c = new GridBagConstraints();
        c.gridx = 1;
        c.gridy = 5;
        c.anchor = GridBagConstraints.WEST;
        fields.add(zero, c);

        JButton save = new JButton("Save");
        save.addActionListener(e -> save());
        JButton clear = new JButton("Clear");
        clear.addActionListener(e -> {
            clearRecord();
            status.setText(" ");
        });
        JPanel buttons = new JPanel(new FlowLayout(FlowLayout.LEFT));
        buttons.add(save);
        buttons.add(clear);

        status.setBorder(BorderFactory.createLoweredBevelBorder());
        status.getAccessibleContext().setAccessibleDescription("Status line");
        JPanel south = new JPanel(new BorderLayout());
        south.add(buttons, BorderLayout.NORTH);
        south.add(status, BorderLayout.SOUTH);

        frame.add(fields, BorderLayout.CENTER);
        frame.add(south, BorderLayout.SOUTH);
        frame.pack();
        frame.setLocation(200, 160);
        frame.setVisible(true);
    }

    static void row(JPanel p, int y, String prompt, JComponent field, JComponent after) {
        JLabel label = new JLabel(prompt);
        label.setLabelFor(field);
        GridBagConstraints c = new GridBagConstraints();
        c.insets = new Insets(4, 6, 4, 6);
        c.gridy = y;
        c.gridx = 0;
        c.anchor = GridBagConstraints.EAST;
        p.add(label, c);
        c.gridx = 1;
        c.anchor = GridBagConstraints.WEST;
        p.add(field, c);
        if (after != null) {
            c.gridx = 2;
            p.add(after, c);
        }
    }

    // listOfValues opens the Cash GL Account list: a Find box that matches
    // the start of a code or description (% is a wildcard), the matches,
    // and OK to put the chosen code into the field.
    void listOfValues() {
        JDialog d = new JDialog(frame, "Cash GL Accounts", true);
        JTextField find = new JTextField(gl.getText(), 22);
        JLabel findLabel = new JLabel("Find");
        findLabel.setLabelFor(find);
        DefaultTableModel model = new DefaultTableModel(new String[] {"Code", "Description"}, 0) {
            @Override
            public boolean isCellEditable(int r, int col) {
                return false;
            }
        };
        JTable table = new JTable(model);
        table.setSelectionMode(ListSelectionModel.SINGLE_SELECTION);
        table.getAccessibleContext().setAccessibleName("Cash GL Accounts");
        Runnable search = () -> {
            model.setRowCount(0);
            String q = find.getText().trim().toLowerCase().replace("%", ".*");
            Arrays.stream(GL)
                    .sorted(Comparator.comparing((String[] g) -> g[1]))
                    .filter(g -> q.isEmpty() || g[0].toLowerCase().matches(q + ".*")
                            || g[1].toLowerCase().matches(q + ".*"))
                    .forEach(model::addRow);
        };
        search.run();
        JButton findButton = new JButton("Find");
        findButton.addActionListener(e -> search.run());
        JButton ok = new JButton("OK");
        Runnable choose = () -> {
            int r = table.getSelectedRow();
            if (r >= 0) {
                gl.setText((String) model.getValueAt(r, 0));
                d.dispose();
            }
        };
        ok.addActionListener(e -> choose.run());
        table.addMouseListener(new MouseAdapter() {
            @Override
            public void mouseClicked(MouseEvent e) {
                if (e.getClickCount() == 2) {
                    choose.run();
                }
            }
        });
        JButton cancel = new JButton("Cancel");
        cancel.addActionListener(e -> d.dispose());

        JPanel top = new JPanel(new FlowLayout(FlowLayout.LEFT));
        top.add(findLabel);
        top.add(find);
        top.add(findButton);
        JPanel bottom = new JPanel(new FlowLayout(FlowLayout.RIGHT));
        bottom.add(ok);
        bottom.add(cancel);
        d.add(top, BorderLayout.NORTH);
        JScrollPane scroll = new JScrollPane(table);
        scroll.setPreferredSize(new java.awt.Dimension(420, 150));
        d.add(scroll, BorderLayout.CENTER);
        d.add(bottom, BorderLayout.SOUTH);
        d.pack();
        d.setLocationRelativeTo(frame);
        d.setVisible(true);
    }

    void save() {
        String n = number.getText().trim();
        String g = gl.getText().trim();
        String m = (String) method.getSelectedItem();
        String max = maxPayment.getText().trim();
        if (n.isEmpty()) {
            status.setText("FRM-40202: Field must be entered: Account Number.");
            return;
        }
        if (name.getText().trim().isEmpty()) {
            status.setText("FRM-40202: Field must be entered: Account Name.");
            return;
        }
        if (g.isEmpty()) {
            status.setText("FRM-40202: Field must be entered: Cash GL Account.");
            return;
        }
        if (Arrays.stream(GL).noneMatch(r -> r[0].equals(g))) {
            status.setText("FRM-40212: Invalid value for field Cash GL Account.");
            return;
        }
        if (m == null || m.isEmpty()) {
            status.setText("FRM-40202: Field must be entered: Payment Method.");
            return;
        }
        if (!max.isEmpty() && !max.matches("\\d+(\\.\\d+)?")) {
            status.setText("FRM-50016: Legal characters are 0-9 - + E .");
            return;
        }
        if (numbers.contains(n)) {
            status.setText("FRM-40508: ORACLE error: unable to INSERT record. ORA-00001: unique constraint violated.");
            return;
        }
        String line = String.join(",",
                LocalDateTime.now().format(DateTimeFormatter.ISO_LOCAL_DATE_TIME), n,
                name.getText().trim().replace(",", " "), g, m, max, zero.isSelected() ? "Y" : "N") + "\n";
        try {
            Files.writeString(saved, line, StandardCharsets.UTF_8, StandardOpenOption.CREATE, StandardOpenOption.APPEND);
        } catch (IOException e) {
            status.setText("FRM-40505: ORACLE error: unable to perform query. " + e.getMessage());
            return;
        }
        numbers.add(n);
        clearRecord();
        status.setText("FRM-40400: Transaction complete: 1 records applied and saved.");
    }

    void clearRecord() {
        number.setText("");
        name.setText("");
        gl.setText("");
        method.setSelectedIndex(0);
        maxPayment.setText("");
        zero.setSelected(false);
    }
}
