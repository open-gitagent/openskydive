// A Swing window with one of each element the real-desktop test acts on,
// read through the Java Access Bridge. Run from source (Java 11+):
// java -Djavax.accessibility.assistive_technologies=com.sun.java.accessibility.AccessBridge Fixture.java
import javax.swing.BoxLayout;
import javax.swing.JButton;
import javax.swing.JCheckBox;
import javax.swing.JComboBox;
import javax.swing.JDialog;
import javax.swing.JFrame;
import javax.swing.JLabel;
import javax.swing.JPanel;
import javax.swing.JPasswordField;
import javax.swing.JScrollPane;
import javax.swing.JTable;
import javax.swing.JTextField;
import javax.swing.SwingUtilities;
import javax.swing.Timer;
import javax.swing.table.DefaultTableModel;

public class Fixture {
    public static void main(String[] args) throws Exception {
        SwingUtilities.invokeAndWait(() -> {
            JFrame frame = new JFrame("Swing Fixture");
            frame.setDefaultCloseOperation(JFrame.EXIT_ON_CLOSE);
            JPanel panel = new JPanel();
            panel.setLayout(new BoxLayout(panel, BoxLayout.Y_AXIS));
            JLabel status = new JLabel("idle");
            JButton button = new JButton("Press me");
            int[] presses = {0};
            button.addActionListener(e -> status.setText("pressed " + (++presses[0])));
            JTextField name = new JTextField(20);
            name.getAccessibleContext().setAccessibleName("Name");
            JCheckBox check = new JCheckBox("Remember");
            JPasswordField password = new JPasswordField(20);
            password.getAccessibleContext().setAccessibleName("Password");
            panel.add(button);
            panel.add(status);
            panel.add(name);
            panel.add(check);
            panel.add(password);
            // a window of its own, as a form's list of values opens one
            JButton details = new JButton("Details");
            details.addActionListener(e -> {
                JDialog d = new JDialog(frame, "Details");
                JButton close = new JButton("Close");
                close.addActionListener(c -> d.dispose());
                d.add(close);
                d.setSize(240, 120);
                d.setLocation(560, 340);
                d.setVisible(true);
            });
            panel.add(details);
            // a change that comes a moment after its press, for a wait
            JButton later = new JButton("Later");
            JLabel laterStatus = new JLabel("not yet");
            Timer timer = new Timer(1500, e -> laterStatus.setText("done later"));
            timer.setRepeats(false);
            later.addActionListener(e -> timer.start());
            panel.add(later);
            panel.add(laterStatus);
            // a table of invoices, read through the bridge's table
            DefaultTableModel model = new DefaultTableModel(new Object[][] {
                {"INV-1", "Acme", "100.00"}, {"INV-2", "Globex", "200.00"}, {"INV-3", "Initech", "300.00"}},
                new Object[] {"Invoice", "Supplier", "Amount"}) {
                @Override
                public boolean isCellEditable(int row, int col) {
                    return false;
                }
            };
            JTable ledger = new JTable(model);
            ledger.getAccessibleContext().setAccessibleName("Ledger");
            JScrollPane scroll = new JScrollPane(ledger);
            scroll.setPreferredSize(new java.awt.Dimension(420, 90));
            panel.add(scroll);
            // a dropdown that is not a text field, saying what was chosen
            JComboBox<String> searchBy = new JComboBox<>(new String[] {"Bank Name", "Bank Number", "Bank Code"});
            searchBy.getAccessibleContext().setAccessibleName("Search By");
            JLabel chose = new JLabel("none chosen");
            searchBy.addActionListener(e -> chose.setText("chose " + searchBy.getSelectedItem()));
            panel.add(searchBy);
            panel.add(chose);
            frame.add(panel);
            frame.setSize(460, 520);
            frame.setLocation(520, 20);
            frame.setVisible(true);
        });
    }
}
