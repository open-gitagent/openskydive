# A WinForms window with one of each element the real-desktop test acts on
# (UI Automation reads WinForms through its MSAA proxy).
Add-Type -AssemblyName System.Windows.Forms
$form = New-Object System.Windows.Forms.Form
$form.Text = 'Forms Fixture'
$form.StartPosition = 'Manual'
$form.Left = 20; $form.Top = 20; $form.Width = 480; $form.Height = 640

$button = New-Object System.Windows.Forms.Button
$button.Text = 'Press me'; $button.Left = 12; $button.Top = 12; $button.Width = 200; $button.Height = 30

$status = New-Object System.Windows.Forms.Label
$status.Text = 'idle'; $status.Left = 12; $status.Top = 52; $status.Width = 200

# a button that may submit, counting its presses, for the check before it
$submit = New-Object System.Windows.Forms.Button
$submit.Text = 'Submit'; $submit.Left = 230; $submit.Top = 12; $submit.Width = 120; $submit.Height = 30
$submitted = New-Object System.Windows.Forms.Label
$submitted.Text = 'not submitted'; $submitted.Left = 230; $submitted.Top = 52; $submitted.Width = 200
$script:submissions = 0
$submit.Add_Click({ $script:submissions++; $submitted.Text = "submitted $script:submissions" })

$name = New-Object System.Windows.Forms.TextBox
$name.AccessibleName = 'Name'; $name.Left = 12; $name.Top = 82; $name.Width = 300

$check = New-Object System.Windows.Forms.CheckBox
$check.Text = 'Remember'; $check.Left = 12; $check.Top = 112; $check.Width = 200

$volume = New-Object System.Windows.Forms.TrackBar
$volume.AccessibleName = 'Volume'; $volume.Minimum = 0; $volume.Maximum = 100; $volume.Value = 10
$volume.Left = 12; $volume.Top = 142; $volume.Width = 300

$password = New-Object System.Windows.Forms.TextBox
$password.AccessibleName = 'Password'; $password.UseSystemPasswordChar = $true
$password.Left = 12; $password.Top = 192; $password.Width = 300

# a change that comes a moment after its press, for a wait
$later = New-Object System.Windows.Forms.Button
$later.Text = 'Later'; $later.Left = 12; $later.Top = 230; $later.Width = 200; $later.Height = 30
$laterStatus = New-Object System.Windows.Forms.Label
$laterStatus.Text = 'not yet'; $laterStatus.Left = 12; $laterStatus.Top = 270; $laterStatus.Width = 200
$timer = New-Object System.Windows.Forms.Timer
$timer.Interval = 1500
$timer.Add_Tick({ $timer.Stop(); $laterStatus.Text = 'done later' })
$later.Add_Click({ $timer.Start() })

# a table of invoices, read through UI Automation's Grid
$ledger = New-Object System.Windows.Forms.DataGridView
$ledger.AccessibleName = 'Ledger'; $ledger.Left = 12; $ledger.Top = 300; $ledger.Width = 420; $ledger.Height = 140
$ledger.ReadOnly = $true; $ledger.AllowUserToAddRows = $false; $ledger.RowHeadersVisible = $false
foreach ($title in 'Invoice', 'Supplier', 'Amount') { [void]$ledger.Columns.Add($title, $title) }
[void]$ledger.Rows.Add('INV-1', 'Acme', '100.00')
[void]$ledger.Rows.Add('INV-2', 'Globex', '200.00')
[void]$ledger.Rows.Add('INV-3', 'Initech', '300.00')

# file dialogs for fill_file_path, each saying in a label what it chose
$open = New-Object System.Windows.Forms.Button
$open.Text = 'Open file'; $open.Left = 12; $open.Top = 450; $open.Width = 140; $open.Height = 30
$export = New-Object System.Windows.Forms.Button
$export.Text = 'Export'; $export.Left = 160; $export.Top = 450; $export.Width = 140; $export.Height = 30
$chosen = New-Object System.Windows.Forms.Label
$chosen.Text = 'nothing chosen'; $chosen.Left = 12; $chosen.Top = 490; $chosen.Width = 400
$open.Add_Click({
  $d = New-Object System.Windows.Forms.OpenFileDialog
  $d.Title = 'Choose a file'
  if ($d.ShowDialog($form) -eq 'OK') { $chosen.Text = 'opened ' + [IO.Path]::GetFileName($d.FileName) }
})
$export.Add_Click({
  $d = New-Object System.Windows.Forms.SaveFileDialog
  $d.Title = 'Save export'
  $d.FileName = 'draft.txt' # offered, as an app's Save As offers the document's name
  if ($d.ShowDialog($form) -eq 'OK') { $chosen.Text = 'saved ' + [IO.Path]::GetFileName($d.FileName) }
})

# a dropdown that is not a text field, saying in a label what was chosen
$searchBy = New-Object System.Windows.Forms.ComboBox
$searchBy.AccessibleName = 'Search By'; $searchBy.DropDownStyle = 'DropDownList'
$searchBy.Left = 12; $searchBy.Top = 520; $searchBy.Width = 200
[void]$searchBy.Items.AddRange(@('Bank Name', 'Bank Number', 'Bank Code'))
$searchBy.SelectedIndex = 0
$choseLabel = New-Object System.Windows.Forms.Label
$choseLabel.Text = 'none chosen'; $choseLabel.Left = 230; $choseLabel.Top = 520; $choseLabel.Width = 200
$searchBy.Add_SelectedIndexChanged({ $choseLabel.Text = 'chose ' + $searchBy.SelectedItem })

# a dropdown that is also a text field, as the Run dialog's Open box is
$city = New-Object System.Windows.Forms.ComboBox
$city.AccessibleName = 'City'; $city.DropDownStyle = 'DropDown'
$city.Left = 12; $city.Top = 556; $city.Width = 200
[void]$city.Items.AddRange(@('Leeds', 'York'))

$script:presses = 0
$button.Add_Click({ $script:presses++; $status.Text = "pressed $script:presses" })
$form.Controls.AddRange(@($button, $status, $submit, $submitted, $name, $check, $volume, $password, $later, $laterStatus, $ledger, $open, $export, $chosen, $searchBy, $choseLabel, $city))
[System.Windows.Forms.Application]::Run($form)
